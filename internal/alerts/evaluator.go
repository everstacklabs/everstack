package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/lib/logger"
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
}

// NewEvaluator creates a new alert Evaluator.
func NewEvaluator(store AlertStore, chConn clickhouse.Conn, notifier *NotificationRouter) *Evaluator {
	return &Evaluator{
		store:    store,
		chConn:   chConn,
		notifier: notifier,
	}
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
	rules, err := e.store.ListAllEnabledRules(ctx)
	if err != nil {
		logger.WithError(err).Warn("alerts: failed to list enabled rules")
		return
	}

	for _, rule := range rules {
		if err := e.evaluateRule(ctx, rule); err != nil {
			logger.WithFields("rule", rule.Name).WithError(err).Warn("alerts: evaluation failed")
		}
	}
}

func (e *Evaluator) evaluateRule(ctx context.Context, rule *AlertRuleRecord) error {
	metricValue, err := e.queryMetric(ctx, rule)
	if err != nil {
		return fmt.Errorf("query metric %s: %w", rule.Metric, err)
	}

	breached := isBreached(rule.Operator, metricValue, rule.Threshold)
	activeEvent, err := e.store.GetActiveEventForRule(ctx, rule.ID)
	if err != nil {
		return fmt.Errorf("get active event: %w", err)
	}

	if breached {
		if activeEvent == nil {
			// New firing — create event and notify
			delivered := e.notifier.NotifyFiring(ctx, rule, metricValue)
			event := &AlertEventRecord{
				ID:                uuid.New().String(),
				TenantID:          rule.TenantID,
				AlertRuleID:       rule.ID,
				Status:            "firing",
				MetricValue:       metricValue,
				Threshold:         rule.Threshold,
				FiredAt:           time.Now(),
				LastNotifiedAt:    sql.NullTime{Time: time.Now(), Valid: delivered > 0},
				NotificationCount: int32(delivered),
			}
			if err := e.store.CreateAlertEvent(ctx, event); err != nil {
				return fmt.Errorf("create event: %w", err)
			}
		} else if activeEvent.Status == "firing" {
			// Already firing — re-notify if interval elapsed
			if !activeEvent.LastNotifiedAt.Valid || time.Since(activeEvent.LastNotifiedAt.Time) >= renotifyInterval {
				delivered := e.notifier.NotifyFiring(ctx, rule, metricValue)
				activeEvent.MetricValue = metricValue
				if delivered > 0 {
					activeEvent.LastNotifiedAt = sql.NullTime{Time: time.Now(), Valid: true}
					activeEvent.NotificationCount += int32(delivered)
				}
				if err := e.store.UpdateAlertEvent(ctx, activeEvent); err != nil {
					return fmt.Errorf("update event: %w", err)
				}
			}
		}
		// If acknowledged, don't re-notify
	} else if activeEvent != nil {
		// Condition OK but active event exists — auto-resolve
		activeEvent.Status = "resolved"
		activeEvent.ResolvedAt = sql.NullTime{Time: time.Now(), Valid: true}
		if err := e.store.UpdateAlertEvent(ctx, activeEvent); err != nil {
			return fmt.Errorf("resolve event: %w", err)
		}
		e.notifier.NotifyResolved(ctx, rule)
	}

	return nil
}

func (e *Evaluator) queryMetric(ctx context.Context, rule *AlertRuleRecord) (float64, error) {
	if e.chConn == nil {
		return 0, fmt.Errorf("clickhouse connection not available")
	}

	window := time.Duration(rule.DurationSeconds) * time.Second
	now := time.Now()
	start := now.Add(-window)

	whereConditions := []string{"Timestamp >= ?", "Timestamp <= ?", "ParentSpanId = ''"}
	args := []interface{}{start, now}

	// Add tenant filter
	if rule.TenantID != "" {
		whereConditions = append(whereConditions, "SpanAttributes['tenant.id'] = ?")
		args = append(args, rule.TenantID)
	}

	// Apply dimension filters from JSONB (model, provider, environment, etc.)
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
				whereConditions = append(whereConditions, "SpanAttributes['deployment.environment'] = ?")
				args = append(args, v)
			}
			if v, ok := filters["user_id"].(string); ok && v != "" {
				whereConditions = append(whereConditions, "SpanAttributes['trace.user_id'] = ?")
				args = append(args, v)
			}
			if v, ok := filters["session_id"].(string); ok && v != "" {
				whereConditions = append(whereConditions, "SpanAttributes['trace.session_id'] = ?")
				args = append(args, v)
			}
		}
	}

	selectExpr, err := metricSelectExpr(rule.Metric)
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

// metricSelectExpr returns the ClickHouse SELECT expression for a given metric key.
func metricSelectExpr(metric string) (string, error) {
	switch metric {
	// ─── Error metrics ───────────────────────────────────────────────
	case "error_rate":
		return "countIf(lower(StatusCode) = 'error') / greatest(count(), 1)", nil
	case "error_count":
		return "toFloat64(countIf(lower(StatusCode) = 'error'))", nil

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
	case "total_cost":
		return "sum(toFloat64OrZero(SpanAttributes['cost.estimated_usd']))", nil
	case "avg_cost_per_request":
		return "sum(toFloat64OrZero(SpanAttributes['cost.estimated_usd'])) / greatest(count(), 1)", nil
	case "cost_savings":
		return "sum(toFloat64OrZero(SpanAttributes['cost.savings_usd']))", nil

	// ─── Token metrics ───────────────────────────────────────────────
	case "total_tokens":
		return "sum(toInt64OrZero(SpanAttributes['llm.tokens.total']))", nil
	case "input_tokens":
		return "sum(toInt64OrZero(SpanAttributes['llm.tokens.input']))", nil
	case "output_tokens":
		return "sum(toInt64OrZero(SpanAttributes['llm.tokens.output']))", nil
	case "avg_tokens_per_request":
		return "sum(toInt64OrZero(SpanAttributes['llm.tokens.total'])) / greatest(count(), 1)", nil

	// ─── Cache metrics ───────────────────────────────────────────────
	case "cache_hit_rate":
		return "countIf(SpanAttributes['cache.hit'] = 'true') / greatest(count(), 1)", nil

	// ─── Carbon metrics ──────────────────────────────────────────────
	case "carbon_emissions":
		return "sum(toFloat64OrZero(SpanAttributes['carbon.saved_grams']))", nil

	// Legacy aliases
	case "hourly_cost":
		return "sum(toFloat64OrZero(SpanAttributes['cost.estimated_usd']))", nil
	case "token_count":
		return "sum(toInt64OrZero(SpanAttributes['llm.tokens.total']))", nil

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
