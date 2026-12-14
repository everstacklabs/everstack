package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	traceshandler "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	"github.com/everstacklabs/everstack/internal/telemetry/otelstatus"
	"github.com/everstacklabs/everstack/internal/telemetry/scores"
	"github.com/google/uuid"
)

const (
	evaluationInterval = 60 * time.Second
	renotifyInterval   = 5 * time.Minute
)

// Evaluator runs a background loop that evaluates alert rules against
// ClickHouse metrics and fires/resolves alerts accordingly.
type Evaluator struct {
	store    AlertStore
	chConn   clickhouse.Conn
	notifier *NotificationRouter
	// gate decides per tenant whether its rules run (the alerts feature);
	// nil runs every tenant's rules.
	gate TenantGate
	// query reads a rule's metric; queryMetric unless a test replaces it.
	query func(ctx context.Context, rule *AlertRuleRecord) (float64, error)
}

// SetGate makes the evaluator skip tenants without the alerts feature, the
// check the alerts RPCs apply, so a workspace that can no longer manage its
// rules stops being alerted by them.
func (e *Evaluator) SetGate(gate TenantGate) { e.gate = gate }

// NewEvaluator creates a new alert Evaluator.
func NewEvaluator(store AlertStore, chConn clickhouse.Conn, notifier *NotificationRouter) *Evaluator {
	e := &Evaluator{
		store:    store,
		chConn:   chConn,
		notifier: notifier,
	}
	e.query = e.queryMetric
	return e
}

// Start begins the evaluation loop. It blocks until the context is cancelled.
func (e *Evaluator) Start(ctx context.Context) error {
	logger.Info("alerts: evaluator started")
	ticker := time.NewTicker(evaluationInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("alerts: evaluator stopped")
			return nil
		case <-ticker.C:
			e.evaluateAll(ctx)
		}
	}
}

// TestNotificationTarget sends a test message through a notification target.
func (e *Evaluator) TestNotificationTarget(ctx context.Context, target *NotificationTargetRecord) error {
	return e.notifier.SendTestNotification(ctx, target)
}

func (e *Evaluator) evaluateAll(ctx context.Context) {
	ctx = WithEntitlementPass(ctx)
	rules, err := e.store.ListAllEnabledRules(ctx)
	if err != nil {
		logger.WithError(err).Warn("alerts: failed to list enabled rules")
		return
	}

	// One feature check per tenant per pass.
	allowed := map[string]bool{}
	for _, rule := range rules {
		if e.gate != nil {
			ok, seen := allowed[rule.TenantID]
			if !seen {
				var err error
				ok, err = e.gate(ctx, rule.TenantID)
				if err != nil {
					logger.WithFields("tenant", rule.TenantID).WithError(err).Warn("alerts: feature check failed; skipping the tenant this pass")
					ok = false
				}
				allowed[rule.TenantID] = ok
			}
			if !ok {
				continue
			}
		}
		effective, err := RuleEffective(ctx, e.store, rule)
		if err != nil {
			logger.WithError(err).Warn("alerts: entitlement lookup failed; skipping rule")
			continue
		}
		if !effective {
			continue
		}
		if err := e.evaluateRule(ctx, rule); err != nil {
			logger.WithFields("rule", rule.Name).WithError(err).Warn("alerts: evaluation failed")
		}
	}
}

func (e *Evaluator) evaluateRule(ctx context.Context, rule *AlertRuleRecord) error {
	// Event-driven rules are fired by an external producer (e.g. the eval
	// runner's regression notifier), not by this ClickHouse-polling loop.
	// They must stay enabled in the store so that producer can look them up
	// by builtin key, but there is no metric for the evaluator to query —
	// skip them here instead of failing with "unsupported metric".
	if isEventDrivenMetric(rule.Metric) {
		return nil
	}

	metricValue, err := e.query(ctx, rule)
	if errors.Is(err, errNoData) {
		// Nothing to judge in this window: leave the rule's state as it is
		// rather than reading the empty aggregate (0) as a breach.
		return nil
	}
	if err != nil {
		return fmt.Errorf("query metric %s: %w", rule.Metric, err)
	}
	return e.applyValue(ctx, rule, metricValue)
}

// applyValue fires, renotifies or resolves a metric rule for one evaluated
// value. Every replica runs this loop, so each transition is claimed in the
// database first and only the replica whose write won sends the
// notification: the event insert (the active-subject unique index), the
// renotify stamp and the resolve are all conditional writes.
func (e *Evaluator) applyValue(ctx context.Context, rule *AlertRuleRecord, metricValue float64) error {
	breached := isBreached(rule.Operator, metricValue, rule.Threshold)
	activeEvent, err := e.store.GetActiveEventForRule(ctx, rule.ID)
	if err != nil {
		return fmt.Errorf("get active event: %w", err)
	}

	if breached {
		if activeEvent == nil {
			// New firing: claim the event, then notify. The claim stamps
			// last_notified_at, so another replica's renotify claim waits
			// out the interval instead of firing right behind it.
			now := time.Now()
			event := &AlertEventRecord{
				ID:             uuid.New().String(),
				TenantID:       rule.TenantID,
				AlertRuleID:    rule.ID,
				Status:         "firing",
				MetricValue:    metricValue,
				Threshold:      rule.Threshold,
				FiredAt:        now,
				LastNotifiedAt: sql.NullTime{Time: now, Valid: true},
			}
			claimed, err := e.store.ClaimAlertEvent(ctx, event)
			if err != nil {
				return fmt.Errorf("create event: %w", err)
			}
			if !claimed {
				return nil // another replica fired it
			}
			delivered := e.notifier.notifyFiring(ctx, rule, metricValue, event.ID)
			if err := e.store.RecordDelivery(ctx, event.ID, delivered, metricValue); err != nil {
				return fmt.Errorf("record delivery: %w", err)
			}
			if delivered == 0 {
				e.retrySoon(ctx, event.ID)
			}
		} else if activeEvent.Status == "firing" {
			// Already firing: re-notify once the interval has passed, on the
			// one replica that claims the renotify.
			claimed, err := e.store.ClaimRenotify(ctx, activeEvent.ID, renotifyInterval)
			if err != nil {
				return fmt.Errorf("claim renotify: %w", err)
			}
			if claimed {
				nctx := ctx
				if activeEvent.NotificationCount > 0 {
					// Email goes out when an alert fires and when it
					// resolves, not every renotify interval.
					nctx = WithoutEmail(ctx)
				}
				delivered := e.notifier.notifyFiring(nctx, rule, metricValue, activeEvent.ID)
				if err := e.store.RecordDelivery(ctx, activeEvent.ID, delivered, metricValue); err != nil {
					return fmt.Errorf("update event: %w", err)
				}
				if delivered == 0 && activeEvent.NotificationCount == 0 {
					e.retrySoon(ctx, activeEvent.ID)
				}
			}
		}
		// If acknowledged, don't re-notify
	} else if activeEvent != nil {
		// Condition OK but active event exists: auto-resolve. Only metric
		// events (subject "") can be resolved here; issue events never
		// auto-resolve.
		resolved, err := e.store.ResolveActiveEvent(ctx, activeEvent.ID, rule.TenantID)
		if err != nil {
			return fmt.Errorf("resolve event: %w", err)
		}
		if resolved {
			e.notifier.NotifyResolved(ctx, rule)
		}
	}

	return nil
}

// retryAfterNothingDelivered is how soon a firing event that reached no
// target is tried again: the next pass, not the renotify interval.
const retryAfterNothingDelivered = evaluationInterval - 5*time.Second

func (e *Evaluator) retrySoon(ctx context.Context, eventID string) {
	if err := e.store.RetryDeliverySoon(ctx, eventID, renotifyInterval, retryAfterNothingDelivered); err != nil {
		logger.WithError(err).Warn("alerts: could not schedule a delivery retry")
	}
}

// isEventDrivenMetric reports whether a rule's metric is fired by an external
// producer rather than evaluated by the polling loop. The "eval." namespace is
// owned by the eval runner (see internal/services/eval_runner/regression_notifier.go),
// which pushes events directly; "issue." by the issues loop
// (internal/issues/issuealerts). The evaluator has no ClickHouse query for
// either, and must never auto-resolve their events.
func isEventDrivenMetric(metric string) bool {
	return strings.HasPrefix(metric, "eval.") || strings.HasPrefix(metric, IssueMetricPrefix)
}

func (e *Evaluator) queryMetric(ctx context.Context, rule *AlertRuleRecord) (float64, error) {
	if e.chConn == nil {
		return 0, fmt.Errorf("clickhouse connection not available")
	}

	// Fail closed on missing tenant. Each downstream query path gated
	// the WHERE clause on `rule.TenantID != ""`, which silently dropped
	// the tenant filter when empty — the rule then evaluated against
	// every tenant's traffic and could fire on someone else's data.
	// AlertRuleRecord.TenantID is required by the schema; if it's empty
	// here, the rule was created malformed and we refuse to evaluate it.
	if strings.TrimSpace(rule.TenantID) == "" {
		return 0, fmt.Errorf("alert rule %s has empty tenant_id; refusing to evaluate cross-tenant", rule.ID)
	}

	// Route score-based metrics to otel_trace_scores table
	if strings.HasPrefix(rule.Metric, "score.") {
		return e.queryScoreMetric(ctx, rule)
	}

	if isUsageMetric(rule.Metric) {
		return e.queryUsageAt(ctx, rule, time.Now())
	}

	// Try pre-aggregated table first; fall back to raw traces for metrics
	// not available in the hourly table (percentiles, cache, carbon, etc.)
	val, err := e.queryTraceMetric(ctx, rule)
	if err != nil && strings.Contains(err.Error(), "unsupported metric for hourly table") {
		return e.queryTraceMetricRaw(ctx, rule)
	}
	return val, err
}

// queryTraceMetric queries metrics from trace_metrics_hourly (pre-aggregated).
func (e *Evaluator) queryTraceMetric(ctx context.Context, rule *AlertRuleRecord) (float64, error) {
	window := time.Duration(rule.DurationSeconds) * time.Second
	now := time.Now()
	start := now.Add(-window)

	// queryMetric guarantees non-empty tenant; bake it into the
	// initial conditions unconditionally so it can never be dropped.
	whereConditions := []string{"period >= toStartOfHour(?)", "period <= ?", "tenant_id = ?"}
	args := []interface{}{start, now, rule.TenantID}

	// Apply dimension filters from JSONB (model, provider, environment, etc.)
	if len(rule.Filters) > 0 {
		var filters map[string]interface{}
		if json.Unmarshal(rule.Filters, &filters) == nil {
			if v, ok := filters["model"].(string); ok && v != "" {
				whereConditions = append(whereConditions, "model = ?")
				args = append(args, v)
			}
			if v, ok := filters["provider"].(string); ok && v != "" {
				whereConditions = append(whereConditions, "provider = ?")
				args = append(args, v)
			}
			if v, ok := filters["environment"].(string); ok && v != "" {
				whereConditions = append(whereConditions, "environment = ?")
				args = append(args, v)
			}
		}
	}

	selectExpr, err := metricsHourlySelectExpr(rule.Metric)
	if err != nil {
		return 0, err
	}

	where := ""
	for i, cond := range whereConditions {
		if i > 0 {
			where += " AND "
		}
		where += cond
	}

	sqlQuery := fmt.Sprintf("SELECT %s FROM trace_metrics_hourly WHERE %s", selectExpr, where)

	rows, err := e.chConn.Query(ctx, sqlQuery, args...)
	if err != nil {
		return 0, fmt.Errorf("clickhouse query: %w", err)
	}
	defer rows.Close()

	var value float64
	if rows.Next() {
		if err := rows.Scan(&value); err != nil {
			return 0, fmt.Errorf("scan metric: %w", err)
		}
	}

	return value, nil
}

// metricsHourlySelectExpr returns the ClickHouse SELECT expression for a given
// metric key when querying from trace_metrics_hourly.
func metricsHourlySelectExpr(metric string) (string, error) {
	switch metric {
	case "error_rate":
		return "if(sum(request_count) > 0, sum(error_count) / sum(request_count), 0)", nil
	case "error_count":
		return "toFloat64(sum(error_count))", nil
	case "avg_latency_ms":
		return "if(sum(request_count) > 0, sum(sum_duration_ns) / sum(request_count) / 1e6, 0)", nil
	case "request_count":
		return "toFloat64(sum(request_count))", nil
	case "requests_per_minute":
		return "toFloat64(sum(request_count))", nil // approximate: total count in window
	default:
		return "", fmt.Errorf("unsupported metric for hourly table: %s", metric)
	}
}

// nanoTimestampBound renders a bound for a comparison against a
// DateTime64(9) column (otel_traces.Timestamp, otel_trace_scores.Timestamp).
//
// clickhouse-go substitutes a time.Time argument as toDateTime('...') — plain
// second-precision DateTime. Comparing that against a DateTime64(9) column
// makes the server attempt a widening conversion that raises, catches, and
// counts a TYPE_MISMATCH in system.errors on every evaluation. The query still
// returns the right answer, so nothing fails, but each score rule burned four
// counted errors per run: ~34k/day on eu-gra-1-prod, enough to bury a real
// type error in the noise. Wrapping the placeholder folds the constant to the
// column's own type at parse time, so no conversion is attempted.
//
// Measured against eu-gra-1-prod: 4 errors per query before, 0 after.
const nanoTimestampBound = "toDateTime64(?, 9)"

// nanoTimestampRange renders the inclusive lower/upper bound pair for a
// DateTime64(9) column. Both query paths share it so a later edit cannot
// reintroduce the plain-placeholder form on one path and not the other.
func nanoTimestampRange(column string) []string {
	return []string{
		column + " >= " + nanoTimestampBound,
		column + " <= " + nanoTimestampBound,
	}
}

// errNoData means a rule's window had no rows to aggregate.
var errNoData = errors.New("no data in window")

// queryScoreMetric queries outcome metrics from the otel_trace_scores table.
// Score metrics use the format "score.<aggregation>.<score_name>" where:
//   - aggregation: avg, rate_true, rate_false, count, min, max
//   - score_name: the Name field in otel_trace_scores (e.g., "task_completion.finished")
//
// Built-in rules read the auto-scoring pipeline's scores only (Source EVAL).
// Rules a tenant writes read every source, since scores sent through the API
// or added by annotation are just as much the tenant's metric.
//
// A window with no scores is errNoData, except for count, where zero scores
// is the answer.
func (e *Evaluator) queryScoreMetric(ctx context.Context, rule *AlertRuleRecord) (float64, error) {
	selectExpr, scoreName, err := scoreMetricSelectExpr(rule.Metric)
	if err != nil {
		return 0, err
	}

	window := time.Duration(rule.DurationSeconds) * time.Second
	now := time.Now()
	start := now.Add(-window)

	// queryMetric guarantees non-empty tenant. See scores.TenantFilter for
	// why this is not a plain Environment match.
	tenantClause, tenantArgs := scores.TenantFilter("", rule.TenantID)
	whereConditions := append(nanoTimestampRange("Timestamp"), "Name = ?")
	if rule.BuiltinKey.Valid {
		whereConditions = append(whereConditions, "Source = 'EVAL'")
	}
	whereConditions = append(whereConditions, tenantClause)
	args := append([]interface{}{start, now, scoreName}, tenantArgs...)

	where := ""
	for i, cond := range whereConditions {
		if i > 0 {
			where += " AND "
		}
		where += cond
	}

	sqlQuery := fmt.Sprintf("SELECT ifNull(toFloat64(%s), nan), count() FROM otel_trace_scores WHERE %s", selectExpr, where)

	rows, err := e.chConn.Query(ctx, sqlQuery, args...)
	if err != nil {
		return 0, fmt.Errorf("clickhouse score query: %w", err)
	}
	defer rows.Close()

	var value float64
	var n uint64
	if rows.Next() {
		if err := rows.Scan(&value, &n); err != nil {
			return 0, fmt.Errorf("scan score metric: %w", err)
		}
	}
	if n == 0 && !strings.HasPrefix(rule.Metric, "score.count.") {
		return 0, errNoData
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		// avg/min/max over scores that carry no numeric value.
		return 0, errNoData
	}

	return value, nil
}

// ScoreName is a score name a tenant has reported, for score alert rules.
type ScoreName struct {
	Name     string
	DataType string
	Count    uint64
	LastSeen time.Time
}

// scoreNamesLookback is how far back ListScoreNames looks.
const scoreNamesLookback = 30 * 24 * time.Hour

// ScoreNames lists the score names a tenant reported in the last 30 days,
// from any source, most recent first.
func (e *Evaluator) ScoreNames(ctx context.Context, tenantID string) ([]ScoreName, error) {
	if e == nil || e.chConn == nil {
		return nil, nil
	}
	if strings.TrimSpace(tenantID) == "" {
		return nil, fmt.Errorf("tenant is required")
	}
	tenantClause, tenantArgs := scores.TenantFilter("", tenantID)
	now := time.Now()
	sqlQuery := fmt.Sprintf(`
		SELECT Name, toString(any(DataType)), count(), max(Timestamp)
		FROM otel_trace_scores
		WHERE %s AND %s
		GROUP BY Name
		ORDER BY max(Timestamp) DESC
		LIMIT 500`,
		strings.Join(nanoTimestampRange("Timestamp"), " AND "), tenantClause)
	args := append([]interface{}{now.Add(-scoreNamesLookback), now}, tenantArgs...)

	rows, err := e.chConn.Query(ctx, sqlQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("clickhouse score names query: %w", err)
	}
	defer rows.Close()

	var out []ScoreName
	for rows.Next() {
		var n ScoreName
		if err := rows.Scan(&n.Name, &n.DataType, &n.Count, &n.LastSeen); err != nil {
			return nil, fmt.Errorf("scan score name: %w", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ValidateScoreMetric reports whether a "score." metric names an aggregation
// the evaluator knows and a score. Other metrics pass through.
func ValidateScoreMetric(metric string) error {
	if !strings.HasPrefix(metric, "score.") {
		return nil
	}
	_, _, err := scoreMetricSelectExpr(metric)
	return err
}

// scoreMetricSelectExpr parses a score metric key and returns the ClickHouse
// SELECT expression and the score name to filter on.
//
// Format: score.<aggregation>.<score_name>
//
// Aggregations:
//   - avg:        average of NumericValue (for numeric scores)
//   - rate_true:  percentage of BooleanValue = 1 (for boolean scores)
//   - rate_false: percentage of BooleanValue = 0 (for boolean scores, e.g., failure rate)
//   - count:      total number of score records
//   - min:        minimum NumericValue
//   - max:        maximum NumericValue
func scoreMetricSelectExpr(metric string) (selectExpr string, scoreName string, err error) {
	// Strip "score." prefix
	rest := strings.TrimPrefix(metric, "score.")
	dotIdx := strings.Index(rest, ".")
	if dotIdx < 0 {
		return "", "", fmt.Errorf("invalid score metric format %q, expected score.<agg>.<name>", metric)
	}

	agg := rest[:dotIdx]
	scoreName = rest[dotIdx+1:]

	if scoreName == "" {
		return "", "", fmt.Errorf("empty score name in metric %q", metric)
	}

	switch agg {
	case "avg":
		selectExpr = "avg(NumericValue)"
	case "rate_true":
		// Ratio of boolean=true scores: count(BooleanValue=1) / count(*)
		selectExpr = "countIf(BooleanValue = 1) / greatest(count(), 1)"
	case "rate_false":
		// Ratio of boolean=false scores: count(BooleanValue=0) / count(*)
		selectExpr = "countIf(BooleanValue = 0) / greatest(count(), 1)"
	case "count":
		selectExpr = "toFloat64(count())"
	case "min":
		selectExpr = "min(NumericValue)"
	case "max":
		selectExpr = "max(NumericValue)"
	default:
		return "", "", fmt.Errorf("unsupported score aggregation %q in metric %q", agg, metric)
	}

	return selectExpr, scoreName, nil
}

func isUsageMetric(metric string) bool {
	switch metric {
	case "total_cost", "hourly_cost", "avg_cost_per_request", "cost_savings",
		"total_tokens", "token_count", "input_tokens", "output_tokens", "avg_tokens_per_request":
		return true
	}
	return false
}

// queryUsageAt evaluates the rule's configured duration, including when its
// legacy metric name is hourly_cost. The hourly view has neither precise
// boundaries nor individual call identities, so it cannot safely be mixed
// with raw edge samples. The aggregate runs in ClickHouse.
func (e *Evaluator) queryUsageAt(ctx context.Context, rule *AlertRuleRecord, end time.Time) (float64, error) {
	if rule.DurationSeconds <= 0 {
		return 0, fmt.Errorf("usage alert duration must be positive")
	}
	var filters struct{ Model, Provider, Environment string }
	if len(rule.Filters) > 0 {
		if err := json.Unmarshal(rule.Filters, &filters); err != nil {
			return 0, fmt.Errorf("invalid usage alert filters: %w", err)
		}
	}
	start := end.Add(-time.Duration(rule.DurationSeconds) * time.Second)
	w := traceshandler.UsageWindow{Tenant: rule.TenantID, Start: start, End: end, Model: filters.Model, Provider: filters.Provider, Environment: filters.Environment}
	var calls string
	var args []any
	incomplete := "incomplete"
	switch rule.Metric {
	case "total_cost", "hourly_cost", "avg_cost_per_request":
		calls, args = w.GenerationCostsSQL()
	case "cost_savings":
		calls, args = w.SavingsSQL()
	case "input_tokens", "output_tokens":
		incomplete += " OR reported_tokens!=input_tokens+output_tokens"
		fallthrough
	case "total_tokens", "token_count", "avg_tokens_per_request":
		calls, args = w.TokensSQL()
	default:
		return 0, fmt.Errorf("unsupported usage metric %q", rule.Metric)
	}
	expr, err := metricSelectExprRaw(rule.Metric)
	if err != nil {
		return 0, err
	}
	sqlQuery := "SELECT " + expr + ", countIf(" + incomplete + ") FROM (" + calls + ") SETTINGS max_execution_time = 30"
	var value float64
	var missing uint64
	if err := e.chConn.QueryRow(ctx, sqlQuery, args...).Scan(&value, &missing); err != nil {
		return 0, fmt.Errorf("query usage window: %w", err)
	}
	// A subtotal is sufficient evidence of an upper threshold breach. It cannot
	// safely resolve one or establish a lower threshold breach.
	if missing > 0 && !((rule.Operator == ">" || rule.Operator == ">=") && isBreached(rule.Operator, value, rule.Threshold)) {
		return 0, errNoData
	}
	return value, nil
}

// queryTraceMetricRaw queries metrics directly from otel_traces for metrics not
// available in the pre-aggregated hourly table (percentiles, cache, carbon, etc.).
func (e *Evaluator) queryTraceMetricRaw(ctx context.Context, rule *AlertRuleRecord) (float64, error) {
	if isUsageMetric(rule.Metric) {
		return e.queryUsageAt(ctx, rule, time.Now())
	}
	window := time.Duration(rule.DurationSeconds) * time.Second
	now := time.Now()
	start := now.Add(-window)

	// queryMetric guarantees non-empty tenant; bake it into the
	// initial conditions unconditionally.
	//
	// Latency/percentile alerts are user-facing — narrow the source set
	// to chat-completion + embeddings so a long-running agent tool
	// loop doesn't push p95 over a customer's threshold and trigger a
	// false page. Agent-turn percentiles get their own metric path
	// when we add it.
	// Tenant predicate uses the bridge form so historical spans emitted
	// before internal/telemetry/tenant_span_processor.go was wired in
	// (which only carry tenant.id on the resource) still match. The
	// empty-string guard on SpanAttributes prevents cross-tenant matches
	// when the gateway's resource happens to be a different tenant —
	// see internal/query/handlers/traces/tenant_filter.go for rationale.
	whereConditions := append(
		nanoTimestampRange("Timestamp"),
		"SpanName IN ('gateway.chat.completion', 'gateway.embeddings')",
		"(SpanAttributes['tenant.id'] = ? OR (SpanAttributes['tenant.id'] = '' AND ResourceAttributes['tenant.id'] = ?))",
	)
	args := []interface{}{start, now, rule.TenantID, rule.TenantID}

	if len(rule.Filters) > 0 {
		var filters map[string]interface{}
		if json.Unmarshal(rule.Filters, &filters) == nil {
			if v, ok := filters["model"].(string); ok && v != "" {
				whereConditions = append(whereConditions, "SpanAttributes['llm.request.model'] = ?")
				args = append(args, v)
			}
			if v, ok := filters["provider"].(string); ok && v != "" {
				whereConditions = append(whereConditions, "SpanAttributes['provider'] = ?")
				args = append(args, v)
			}
			if v, ok := filters["environment"].(string); ok && v != "" {
				whereConditions = append(whereConditions, "ResourceAttributes['deployment.environment'] = ?")
				args = append(args, v)
			}
		}
	}

	selectExpr, err := metricSelectExprRaw(rule.Metric)
	if err != nil {
		return 0, err
	}

	where := ""
	for i, cond := range whereConditions {
		if i > 0 {
			where += " AND "
		}
		where += cond
	}

	sqlQuery := fmt.Sprintf("SELECT %s FROM otel_traces WHERE %s", selectExpr, where)

	rows, err := e.chConn.Query(ctx, sqlQuery, args...)
	if err != nil {
		return 0, fmt.Errorf("clickhouse query: %w", err)
	}
	defer rows.Close()

	var value float64
	if rows.Next() {
		if err := rows.Scan(&value); err != nil {
			return 0, fmt.Errorf("scan metric: %w", err)
		}
	}
	return value, nil
}

// metricSelectExprRaw returns the ClickHouse SELECT expression for metrics
// that require raw otel_traces data (percentiles, cache, carbon, etc.).
func metricSelectExprRaw(metric string) (string, error) {
	switch metric {
	// ─── Error metrics ───────────────────────────────────────────────
	case "error_rate":
		return "countIf(" + otelstatus.IsError(otelstatus.Column) + ") / greatest(count(), 1)", nil
	case "error_count":
		return "toFloat64(countIf(" + otelstatus.IsError(otelstatus.Column) + "))", nil

	// ─── Latency metrics ─────────────────────────────────────────────
	case "avg_latency_ms":
		return "avg(toInt64(Duration)) / 1e6", nil
	case "p50_latency_ms":
		return "quantile(0.5)(toInt64(Duration)) / 1e6", nil
	case "p95_latency_ms":
		return "quantile(0.95)(toInt64(Duration)) / 1e6", nil
	case "p99_latency_ms":
		return "quantile(0.99)(toInt64(Duration)) / 1e6", nil
	case "max_latency_ms":
		return "max(toInt64(Duration)) / 1e6", nil

	// ─── Throughput metrics ──────────────────────────────────────────
	case "request_count":
		return "toFloat64(count())", nil
	case "requests_per_minute":
		return "toFloat64(count()) / greatest(dateDiff('minute', min(Timestamp), max(Timestamp)), 1)", nil

	// ─── Cost metrics ────────────────────────────────────────────────
	case "total_cost", "hourly_cost", "cost_savings":
		return "ifNull(sum(cost),toFloat64(0))", nil
	case "avg_cost_per_request":
		return "ifNull(sum(cost),toFloat64(0))/greatest(uniqExact(TraceId),1)", nil

	// ─── Token metrics ───────────────────────────────────────────────
	case "total_tokens", "token_count":
		return "toFloat64(sum(reported_tokens))", nil
	case "input_tokens":
		return "toFloat64(sum(input_tokens))", nil
	case "output_tokens":
		return "toFloat64(sum(output_tokens))", nil
	case "avg_tokens_per_request":
		return "sum(reported_tokens) / greatest(uniqExact(TraceId),1)", nil

	// ─── Cache metrics ───────────────────────────────────────────────
	case "cache_hit_rate":
		return "countIf(SpanAttributes['cache.hit'] = 'true') / greatest(count(), 1)", nil

	// ─── Carbon metrics ──────────────────────────────────────────────
	case "carbon_emissions":
		return "sum(toFloat64OrZero(SpanAttributes['carbon.saved_grams']))", nil

	default:
		return "", fmt.Errorf("unsupported metric: %s", metric)
	}
}

func isBreached(operator string, value, threshold float64) bool {
	switch operator {
	case ">":
		return value > threshold
	case "<":
		return value < threshold
	case ">=":
		return value >= threshold
	case "<=":
		return value <= threshold
	default:
		return false
	}
}
