package traces

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/telemetry/otelstatus"
)

// The metrics engine answers "metric, optionally by dimension, over a window"
// for the Metrics page. Every query is built from two pieces: a per-sample
// subquery that turns raw otel_traces spans into one row per sample, and an
// outer aggregate picked from the metric catalog below.
//
// Two populations exist and are never mixed in one number:
//
//   - Requests: one row per trace. The per-trace rules (root-preferred
//     duration, any-span-failed status, latest-successful-generation model and
//     provider, generation-only token and cost sums) are the ones the Traces
//     list uses, so a number here reconciles with the list it links to.
//   - LLM calls: one row per generation span, i.e. one upstream model call.
//
// The page used to read a hourly rollup (trace_metrics_hourly) that counted
// two gateway span names only and took tokens and cost from provider spans
// only. Agent runs, workflow runs and SDK-ingested traces were invisible, and
// cost stamped on the gateway span was dropped. Reading raw spans through the
// shared semantic-convention fragments fixes all of that for the data already
// stored, with no backfill. Raw spans are kept for 30 days, which bounds the
// window this engine can answer.

type metricLevel int

const (
	levelRequest metricLevel = iota
	levelLLMCall
)

// metricDef describes one catalog metric.
type metricDef struct {
	Level metricLevel
	// Expr aggregates the level's sample columns into a Float64.
	Expr string
	// ZeroFilled marks count-like metrics: an empty bucket is a real 0, so
	// time series carry every bucket in the window.
	ZeroFilled bool
	// Summable marks metrics whose groups add up to the ungrouped total, which
	// is what makes an "other" series meaningful.
	Summable bool
}

func sumMetric(expr string) metricDef {
	return metricDef{Expr: expr, ZeroFilled: true, Summable: true}
}

func quantileMs(q, col string) string {
	return fmt.Sprintf("ifNotFinite(quantile(%s)(%s) / 1e6, 0)", q, col)
}

func ratio(num, den string) string {
	return fmt.Sprintf("if(%[2]s > 0, %[1]s / %[2]s, 0)", num, den)
}

var requestMetrics = map[string]metricDef{
	"request_count":      sumMetric("toFloat64(count())"),
	"error_count":        sumMetric("toFloat64(countIf(is_error))"),
	"error_rate":         {Expr: ratio("countIf(is_error)", "count()")},
	"avg_latency_ms":     {Expr: "ifNotFinite(avg(duration_ns) / 1e6, 0)"},
	"p50_latency_ms":     {Expr: quantileMs("0.50", "duration_ns")},
	"p95_latency_ms":     {Expr: quantileMs("0.95", "duration_ns")},
	"p99_latency_ms":     {Expr: quantileMs("0.99", "duration_ns")},
	"total_cost":         sumMetric("toFloat64(sum(cost))"),
	"cost_per_request":   {Expr: ratio("sum(cost)", "count()")},
	"total_tokens":       sumMetric("toFloat64(sum(reported_tokens))"),
	"input_tokens":       sumMetric("toFloat64(sum(input_tokens))"),
	"output_tokens":      sumMetric("toFloat64(sum(output_tokens))"),
	"cached_tokens":      sumMetric("toFloat64(sum(cached_tokens))"),
	"reasoning_tokens":   sumMetric("toFloat64(sum(reasoning_tokens))"),
	"tokens_per_request": {Expr: ratio("sum(reported_tokens)", "count()")},
	// Distinct counts are real zeros in an empty bucket but do not add up
	// across groups (one user can appear under two models).
	"active_users":      {Expr: "toFloat64(uniqExactIf(user_id, user_id != ''))", ZeroFilled: true},
	"active_sessions":   {Expr: "toFloat64(uniqExactIf(session_id, session_id != ''))", ZeroFilled: true},
	"agent_turn_count":  sumMetric("toFloat64(sum(agent_turns))"),
	"avg_agent_turn_ms": {Expr: ratio("sum(agent_turn_ns) / 1e6", "sum(agent_turns)")},
}

var llmCallMetrics = map[string]metricDef{
	"llm_call_count":     sumMetric("toFloat64(count())"),
	"llm_error_count":    sumMetric("toFloat64(countIf(is_error))"),
	"llm_error_rate":     {Expr: ratio("countIf(is_error)", "count()")},
	"llm_avg_latency_ms": {Expr: "ifNotFinite(avg(duration_ns) / 1e6, 0)"},
	"llm_p50_latency_ms": {Expr: quantileMs("0.50", "duration_ns")},
	"llm_p95_latency_ms": {Expr: quantileMs("0.95", "duration_ns")},
	"ttft_p50":           {Expr: "ifNotFinite(quantileIf(0.50)(ttft_ms, has_ttft), 0)"},
	"ttft_p95":           {Expr: "ifNotFinite(quantileIf(0.95)(ttft_ms, has_ttft), 0)"},
	// Output tokens per second of model time, over calls that reported output
	// tokens. Calls without usage would otherwise add time and no tokens.
	"output_tokens_per_sec": {Expr: ratio("sumIf(output_tokens, output_tokens > 0)", "(sumIf(duration_ns, output_tokens > 0) / 1e9)")},
}

// metricAliases keeps the short names the breakdown RPC has always accepted.
var metricAliases = map[string]string{
	"requests":    "request_count",
	"errors":      "error_count",
	"cost":        "total_cost",
	"tokens":      "total_tokens",
	"trace_count": "request_count",
}

// metricSampleFilter narrows the samples a metric is computed over. A TTFT
// percentile only exists for calls that reported one; without the filter a
// bucket of non-streaming calls would come back as a real-looking 0.
var metricSampleFilter = map[string]string{
	"ttft_p50":              "has_ttft",
	"ttft_p95":              "has_ttft",
	"output_tokens_per_sec": "output_tokens > 0",
	"avg_agent_turn_ms":     "agent_turns > 0",
}

// resolveMetric returns the canonical name and definition of a metric.
func resolveMetric(name string) (string, metricDef, bool) {
	if canonical, ok := metricAliases[name]; ok {
		name = canonical
	}
	if def, ok := requestMetrics[name]; ok {
		def.Level = levelRequest
		return name, def, true
	}
	if def, ok := llmCallMetrics[name]; ok {
		def.Level = levelLLMCall
		return name, def, true
	}
	return name, metricDef{}, false
}

// canonicalMetric accepts only the catalog's own names, not the short aliases
// the breakdown RPC takes, so anything stored or composed from metric names
// holds exactly one spelling of each.
func canonicalMetric(name string) (metricDef, error) {
	canonical, def, ok := resolveMetric(name)
	if !ok || canonical != name {
		return metricDef{}, fmt.Errorf("unknown metric %q", name)
	}
	return def, nil
}

// dimensionColumns maps a public dimension name to the sample column it groups
// by, per level. A dimension missing from a level is not valid for it.
var dimensionColumns = map[metricLevel]map[string]string{
	levelRequest: {
		"model":               "model",
		"provider":            "provider",
		"environment":         "environment",
		"trace_name":          "trace_name",
		"kind":                "kind",
		"user":                "user_id",
		"session":             "session_id",
		"provider_api_key_id": "provider_key",
	},
	levelLLMCall: {
		"model":               "model",
		"provider":            "provider",
		"environment":         "environment",
		"provider_api_key_id": "provider_key",
		"error_type":          "error_type",
		"status_code":         "status_code",
	},
}

func resolveDimension(level metricLevel, name string) (string, bool) {
	col, ok := dimensionColumns[level][name]
	return col, ok
}

// validateMetricQuery checks a metric and an optional dimension together, since
// a dimension is only meaningful for the level its metric belongs to.
func validateMetricQuery(metric, groupBy string) error {
	_, def, ok := resolveMetric(metric)
	if !ok {
		return fmt.Errorf("invalid metric: %s", metric)
	}
	if groupBy == "" {
		return nil
	}
	if _, ok := resolveDimension(def.Level, groupBy); !ok {
		return fmt.Errorf("metric %s cannot be grouped by %s", metric, groupBy)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Sample subqueries
// ---------------------------------------------------------------------------

const environmentSQL = "ResourceAttributes['deployment.environment']"

// traceKindSQL classifies a trace by what ran in it. Order matters: a workflow
// that calls an agent is a workflow, an agent that calls the gateway is an
// agent run.
const traceKindSQL = `multiIf(
			max(SpanName LIKE 'workflow.%') = 1, 'workflow',
			max(SpanName LIKE 'agent.%' OR SpanName LIKE 'agents.%') = 1, 'agent',
			max(SpanName LIKE 'gateway.%') = 1, 'gateway',
			max(SpanName LIKE 'sandbox.%') = 1, 'sandbox',
			max(` + isGenerationSpanSQL + `) = 1, 'llm',
			'other')`

// servedModelSQL is the gateway's own record of the model, used when no
// generation span names one (embeddings, cache hits, requests that failed
// before reaching a provider).
const servedModelSQL = "coalesce(nullIf(SpanAttributes['model.served'], ''), nullIf(SpanAttributes['model.resolved'], ''), nullIf(SpanAttributes['model.requested'], ''), '')"

// HeartbeatExclusionSQL keeps collector liveness spans out of trace populations.
const HeartbeatExclusionSQL = "SpanName != 'telemetry.heartbeat'"

// metricsWindow is the half-open [Start, End) span-time range a query reads.
// Half-open so a window and the comparison window before it never share a
// sample.
type metricsWindow struct {
	TenantID string
	Start    time.Time
	End      time.Time
}

func (w metricsWindow) where() (string, []interface{}) {
	tenantClause, tenantArgs := tenantBridgeFilter(w.TenantID)
	args := append([]interface{}{}, tenantArgs...)
	args = append(args, w.Start, w.End)
	return tenantClause + " AND Timestamp >= ? AND Timestamp < ? AND " + HeartbeatExclusionSQL, args
}

// requestSamplesSQL returns the per-trace subquery and its args.
func requestSamplesSQL(w metricsWindow) (string, []interface{}) {
	return requestSamplesWithConditionSQL(w, "", nil, true)
}

// requestSamplesWithConditionSQL accepts an additional trusted SQL condition on
// spans, before aggregation. Identity lookups use it to select candidate traces
// without discarding their child spans. Values must be supplied as arguments.
func requestSamplesWithConditionSQL(w metricsWindow, condition string, conditionArgs []interface{}, includeUsage bool) (string, []interface{}) {
	where, args := w.where()
	if condition != "" {
		where += " AND (" + condition + ")"
		args = append(args, conditionArgs...)
	}
	modelFrag, providerFrag := modelSQL(), providerSQL()
	isErr := otelstatus.IsError(otelstatus.Column)
	keyFrag := coalesceString("SpanAttributes", providerKeyAttrs)
	usage := ""
	if includeUsage {
		usage = usageRecordsSQL() + ","
	}
	sql := fmt.Sprintf(`
		SELECT
			TraceId,
			min(Timestamp) AS ts,
			max(Timestamp) AS last_ts,
			coalesce(
				nullIf(maxIf(SpanAttributes['trace.name'], ParentSpanId = ''), ''),
				nullIf(anyIf(SpanName, ParentSpanId = ''), ''),
				argMin(SpanName, Timestamp)
			) AS trace_name,
			%[1]s AS kind,
			anyIf(%[2]s, %[2]s != '') AS environment,
			%[3]s AS is_error,
			toFloat64(if(
				countIf(ParentSpanId = '') > 0,
				maxIf(Duration, ParentSpanId = ''),
				max(toUnixTimestamp64Nano(Timestamp) + Duration) - min(toUnixTimestamp64Nano(Timestamp))
			)) AS duration_ns,
			coalesce(nullIf(%[4]s, ''), nullIf(anyIf(%[5]s, %[5]s != ''), ''), '') AS model,
			%[6]s AS provider,
			argMaxIf(%[7]s, Timestamp, %[7]s != '') AS provider_key,
			%[8]s AS user_id,
			%[9]s AS session_id,
			%[10]s
			toFloat64(countIf(SpanName LIKE 'agent.turn.%%')) AS agent_turns,
			toFloat64(sumIf(Duration, SpanName LIKE 'agent.turn.%%')) AS agent_turn_ns
		FROM otel_traces
		WHERE %[11]s
		GROUP BY TraceId`,
		traceKindSQL,
		environmentSQL,
		"max("+isErr+")",
		latestSuccessfulGenExpr(modelFrag, providerFrag, modelFrag),
		servedModelSQL,
		latestSuccessfulGenExpr(providerFrag, providerFrag, modelFrag),
		keyFrag,
		rootPreferred(userSQL()),
		rootPreferred(sessionSQL()),
		usage,
		where,
	)
	if includeUsage {
		sql = usageRollupSQL(sql)
	}
	return sql, args
}

// llmCallSamplesSQL returns the per-generation-span subquery and its args.
func llmCallSamplesSQL(w metricsWindow) (string, []interface{}) {
	where, args := w.where()
	ttft := ttftSQL()
	sql := fmt.Sprintf(`
		SELECT
			TraceId,
			Timestamp AS ts,
			%[1]s AS model,
			%[2]s AS provider,
			%[3]s AS provider_key,
			%[4]s AS environment,
			%[5]s AS is_error,
			toFloat64(Duration) AS duration_ns,
			toFloat64OrZero(%[6]s) AS ttft_ms,
			%[6]s != '' AS has_ttft,
			toFloat64(%[7]s) AS output_tokens,
			SpanAttributes['error.type'] AS error_type,
			SpanAttributes['http.status_code'] AS status_code
		FROM otel_traces
		WHERE %[8]s AND %[9]s`,
		modelSQL(),
		providerSQL(),
		coalesceString("SpanAttributes", providerKeyAttrs),
		environmentSQL,
		otelstatus.IsError(otelstatus.Column),
		ttft,
		outputTokensSQL(),
		where,
		isGenerationSpanSQL,
	)
	return sql, args
}

func samplesSQL(level metricLevel, w metricsWindow, expressions ...string) (string, []interface{}) {
	if level == levelLLMCall {
		return llmCallSamplesSQL(w)
	}
	// These are the internal metric registry expressions, never user SQL.
	// Count, latency and error queries need no usage attributes or graph.
	for _, expr := range expressions {
		if strings.Contains(expr, "cost") || strings.Contains(expr, "_tokens") || strings.Contains(expr, "priced_spans") {
			return requestSamplesSQL(w)
		}
	}
	return requestSamplesWithConditionSQL(w, "", nil, len(expressions) == 0)
}

// metricsFilters are the page-level dimension filters. They apply to the
// sample columns, so they mean the same thing for every metric and dimension.
type metricsFilters struct {
	Models       []string
	Providers    []string
	Environments []string
	// Kinds restricts to requests of these kinds. An LLM call has no kind of
	// its own, so on that level it means "calls made inside such a request".
	Kinds []string
}

// conditions returns the WHERE conditions and args that apply the filters to
// the given level's sample rows.
func (f metricsFilters) conditions(level metricLevel, w metricsWindow) ([]string, []interface{}) {
	var conds []string
	var args []interface{}
	add := func(col string, values []string) {
		if len(values) == 0 {
			return
		}
		conds = append(conds, fmt.Sprintf("%s IN (%s)", col, buildPlaceholders(len(values))))
		for _, v := range values {
			args = append(args, v)
		}
	}
	add("model", f.Models)
	add("provider", f.Providers)
	add("environment", f.Environments)
	if len(f.Kinds) > 0 {
		if level == levelRequest {
			add("kind", f.Kinds)
		} else {
			inner, innerArgs := requestSamplesWithConditionSQL(w, "", nil, false)
			conds = append(conds, fmt.Sprintf("TraceId IN (SELECT TraceId FROM (%s) WHERE kind IN (%s))", inner, buildPlaceholders(len(f.Kinds))))
			args = append(args, innerArgs...)
			for _, k := range f.Kinds {
				args = append(args, k)
			}
		}
	}
	return conds, args
}

// metricsQuerySettings bounds a metrics read. A window over raw spans can be
// large; a slow chart must not be able to pin a ClickHouse thread forever.
const metricsQuerySettings = " SETTINGS max_execution_time = 30"

func whereClause(conds []string) string {
	if len(conds) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(conds, " AND ")
}

// ---------------------------------------------------------------------------
// Buckets
// ---------------------------------------------------------------------------

type bucketStep struct {
	Name     string
	Duration time.Duration
	// Interval is the ClickHouse INTERVAL literal.
	Interval string
}

// bucketSteps is ordered fine to coarse; coarsening walks it forward.
var bucketSteps = []bucketStep{
	{"minute", time.Minute, "1 MINUTE"},
	{"5minute", 5 * time.Minute, "5 MINUTE"},
	{"15minute", 15 * time.Minute, "15 MINUTE"},
	{"hour", time.Hour, "1 HOUR"},
	{"6hour", 6 * time.Hour, "6 HOUR"},
	{"day", 24 * time.Hour, "1 DAY"},
}

// maxBuckets caps the points one series can carry. Past it the chart cannot
// show the detail anyway and the response only gets heavier.
const maxBuckets = 750

// resolveBucketStep returns the step for a requested granularity, coarsened
// until the window fits in maxBuckets. Unknown names fall back to hourly.
func resolveBucketStep(granularity string, window time.Duration) bucketStep {
	idx := 3
	for i, s := range bucketSteps {
		if s.Name == granularity {
			idx = i
			break
		}
	}
	for idx < len(bucketSteps)-1 && window/bucketSteps[idx].Duration > maxBuckets {
		idx++
	}
	return bucketSteps[idx]
}

// bucketSQL floors a sample timestamp to its UTC-aligned bucket start. The
// toDateTime wrapper normalises the Date that day intervals return.
func (s bucketStep) bucketSQL(col string) string {
	return fmt.Sprintf("toDateTime(toStartOfInterval(%s, INTERVAL %s, 'UTC'), 'UTC')", col, s.Interval)
}

// bucketStarts lists every bucket start that overlaps [start, end). All steps
// divide a UTC day, so truncating the Unix time matches ClickHouse's
// toStartOfInterval in UTC.
func (s bucketStep) bucketStarts(start, end time.Time) []time.Time {
	var out []time.Time
	for t := start.UTC().Truncate(s.Duration); t.Before(end); t = t.Add(s.Duration) {
		out = append(out, t)
	}
	return out
}

// ---------------------------------------------------------------------------
// Queries
// ---------------------------------------------------------------------------

const otherSeriesLabel = "other"

// queryTotals evaluates several aggregates of one level over the window in a
// single pass and returns them by column name.
func queryTotals(ctx context.Context, conn clickhouse.Conn, level metricLevel, w metricsWindow, f metricsFilters, columns map[string]string) (map[string]float64, error) {
	names := make([]string, 0, len(columns))
	for name := range columns {
		names = append(names, name)
	}
	sort.Strings(names)
	selects := make([]string, 0, len(names))
	for _, name := range names {
		selects = append(selects, fmt.Sprintf("%s AS `%s`", columns[name], name))
	}

	inner, args := samplesSQL(level, w, selects...)
	conds, filterArgs := f.conditions(level, w)
	args = append(args, filterArgs...)
	sql := fmt.Sprintf("SELECT %s FROM (%s) %s%s", strings.Join(selects, ", "), inner, whereClause(conds), metricsQuerySettings)

	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query metric totals: %w", err)
	}
	defer rows.Close()

	out := make(map[string]float64, len(names))
	if rows.Next() {
		values := make([]float64, len(names))
		dest := make([]interface{}, len(names))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("failed to scan metric totals: %w", err)
		}
		for i, name := range names {
			out[name] = values[i]
		}
	}
	return out, rows.Err()
}

// metricSeriesQuery is one time-series request against the engine.
type metricSeriesQuery struct {
	Metric  string
	GroupBy string
	Step    bucketStep
	Limit   int
	Filters metricsFilters
}

// querySeries returns the metric's time series over the window. Ungrouped it
// is a single series named after the metric; grouped it is one series per top
// group, ordered by volume, plus "other" for summable metrics.
func querySeries(ctx context.Context, conn clickhouse.Conn, w metricsWindow, q metricSeriesQuery) ([]MetricsTimeSeriesResult, error) {
	name, def, ok := resolveMetric(q.Metric)
	if !ok {
		return nil, fmt.Errorf("invalid metric: %s", q.Metric)
	}

	conds, filterArgs := q.Filters.conditions(def.Level, w)
	if sample := metricSampleFilter[name]; sample != "" {
		conds = append(conds, sample)
	}

	labelExpr := ""
	var order []string
	var labelArgs []interface{}
	if q.GroupBy != "" {
		col, ok := resolveDimension(def.Level, q.GroupBy)
		if !ok {
			return nil, fmt.Errorf("metric %s cannot be grouped by %s", q.Metric, q.GroupBy)
		}
		top, err := queryTopGroups(ctx, conn, w, name, def, col, q.Filters, q.Limit)
		if err != nil {
			return nil, err
		}
		if len(top) == 0 {
			return []MetricsTimeSeriesResult{}, nil
		}
		order = top
		placeholders := buildPlaceholders(len(top))
		for _, k := range top {
			labelArgs = append(labelArgs, k)
		}
		conds = append(conds, col+" != ''")
		if def.Summable {
			labelExpr = fmt.Sprintf("if(%s IN (%s), %s, '%s')", col, placeholders, col, otherSeriesLabel)
		} else {
			labelExpr = col
			conds = append(conds, fmt.Sprintf("%s IN (%s)", col, placeholders))
		}
	}

	inner, args := samplesSQL(def.Level, w, def.Expr)
	var sql string
	if labelExpr == "" {
		args = append(args, filterArgs...)
		sql = fmt.Sprintf(`SELECT %s AS bucket, %s AS value%s FROM (%s) %s GROUP BY bucket ORDER BY bucket ASC%s`,
			q.Step.bucketSQL("ts"), def.Expr, metricCoverageSQL(name), inner, whereClause(conds), metricsQuerySettings)
	} else {
		// Placeholder order follows the SQL text: the label expression (only
		// when it carries the IN list) precedes the subquery, the WHERE
		// conditions follow it.
		ordered := []interface{}{}
		if def.Summable {
			ordered = append(ordered, labelArgs...)
			ordered = append(ordered, args...)
			ordered = append(ordered, filterArgs...)
		} else {
			ordered = append(ordered, args...)
			ordered = append(ordered, filterArgs...)
			ordered = append(ordered, labelArgs...)
		}
		args = ordered
		sql = fmt.Sprintf(`SELECT %s AS bucket, %s AS value, %s AS label%s FROM (%s) %s GROUP BY bucket, label ORDER BY bucket ASC%s`,
			q.Step.bucketSQL("ts"), def.Expr, labelExpr, metricCoverageSQL(name), inner, whereClause(conds), metricsQuerySettings)
	}

	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query metrics time series: %w", err)
	}
	defer rows.Close()

	byLabel := map[string]map[int64]TimeSeriesBucketResult{}
	for rows.Next() {
		b := TimeSeriesBucketResult{Label: name}
		dest := []any{&b.Timestamp, &b.Value}
		if labelExpr != "" {
			dest = append(dest, &b.Label)
		}
		if isCostMetric(name) {
			b.CostCoverage = &MetricCostCoverage{}
			dest = b.CostCoverage.scanTargets(dest)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("failed to scan time series row: %w", err)
		}
		if name == "cost_per_request" && !b.CostCoverage.available(name) {
			continue
		}
		if byLabel[b.Label] == nil {
			byLabel[b.Label] = map[int64]TimeSeriesBucketResult{}
		}
		byLabel[b.Label][b.Timestamp.Unix()] = b
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating time series: %w", err)
	}

	if labelExpr == "" {
		order = []string{name}
	} else if _, hasOther := byLabel[otherSeriesLabel]; hasOther && def.Summable {
		// A dimension can have a real value called "other" (the trace kind
		// does). It then shares the series with the roll-up; listing the
		// label a second time would return, and stack, the same series twice.
		listed := false
		for _, label := range order {
			if label == otherSeriesLabel {
				listed = true
				break
			}
		}
		if !listed {
			order = append(order, otherSeriesLabel)
		}
	}

	starts := q.Step.bucketStarts(w.Start, w.End)
	results := make([]MetricsTimeSeriesResult, 0, len(order))
	for _, label := range order {
		values := byLabel[label]
		// A grouped series with no rows was only in the ranking; skip it. The
		// ungrouped series is always returned so a zero-filled metric draws a
		// flat zero line for an idle window.
		if values == nil && (labelExpr != "" || !def.ZeroFilled) {
			continue
		}
		series := MetricsTimeSeriesResult{MetricName: label, Buckets: make([]TimeSeriesBucketResult, 0, len(starts))}
		for _, start := range starts {
			value, ok := values[start.Unix()]
			if !ok && !def.ZeroFilled {
				continue
			}
			if !ok {
				value = TimeSeriesBucketResult{Timestamp: start, Label: label}
				if isCostMetric(name) {
					value.CostCoverage = &MetricCostCoverage{}
				}
			}
			series.Buckets = append(series.Buckets, value)
		}
		results = append(results, series)
	}
	return results, nil
}

// queryTopGroups ranks a dimension's values over the whole window. Summable
// metrics rank by their own value; the rest rank by sample count, since "the
// top models by p95" would surface whichever model ran once and slowly.
func queryTopGroups(ctx context.Context, conn clickhouse.Conn, w metricsWindow, name string, def metricDef, col string, f metricsFilters, limit int) ([]string, error) {
	rank := "count()"
	if def.Summable {
		rank = def.Expr
	}
	conds, filterArgs := f.conditions(def.Level, w)
	conds = append(conds, col+" != ''")
	if sample := metricSampleFilter[name]; sample != "" {
		conds = append(conds, sample)
	}
	inner, args := samplesSQL(def.Level, w, def.Expr)
	args = append(args, filterArgs...)
	args = append(args, limit)
	sql := fmt.Sprintf(`SELECT %s AS key FROM (%s) %s GROUP BY key ORDER BY %s DESC, key ASC LIMIT ?%s`,
		col, inner, whereClause(conds), rank, metricsQuerySettings)

	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to rank metric groups: %w", err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("failed to scan metric group: %w", err)
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// metricBreakdownQuery is one Top-N request against the engine.
type metricBreakdownQuery struct {
	Metric  string
	GroupBy string
	Limit   int
	Filters metricsFilters
	// RestrictKeys, when set, returns exactly these groups (used to look up
	// the previous window's value for the current window's top groups).
	RestrictKeys []string
	// Ascending ranks smallest first (for example the fastest models).
	Ascending bool
}

// queryBreakdown returns the dimension's values ranked by the metric.
func queryBreakdown(ctx context.Context, conn clickhouse.Conn, w metricsWindow, q metricBreakdownQuery) (MetricsBreakdownResult, error) {
	result := MetricsBreakdownResult{Rows: []MetricsBreakdownRowResult{}}
	name, def, ok := resolveMetric(q.Metric)
	if !ok {
		return result, fmt.Errorf("invalid metric: %s", q.Metric)
	}
	col, ok := resolveDimension(def.Level, q.GroupBy)
	if !ok {
		return result, fmt.Errorf("metric %s cannot be grouped by %s", q.Metric, q.GroupBy)
	}

	conds, filterArgs := q.Filters.conditions(def.Level, w)
	conds = append(conds, col+" != ''")
	if sample := metricSampleFilter[name]; sample != "" {
		conds = append(conds, sample)
	}

	inner, innerArgs := samplesSQL(def.Level, w, def.Expr)
	args := append(append([]interface{}{}, innerArgs...), filterArgs...)
	limit := q.Limit
	if len(q.RestrictKeys) > 0 {
		conds = append(conds, fmt.Sprintf("%s IN (%s)", col, buildPlaceholders(len(q.RestrictKeys))))
		for _, k := range q.RestrictKeys {
			args = append(args, k)
		}
		limit = len(q.RestrictKeys)
	}
	args = append(args, limit)

	// The dominant provider lets the UI put a provider mark next to a model
	// or a provider key.
	providerExpr := "''"
	if q.GroupBy == "model" || q.GroupBy == "provider_api_key_id" {
		providerExpr = "topKIf(1)(provider, provider != '')[1]"
	}

	direction := "DESC"
	if q.Ascending {
		direction = "ASC"
	}
	// Count the groups that survived HAVING, before LIMIT. A second scan
	// could see a different set of prices and repeat the full usage graph.
	sql := fmt.Sprintf(`SELECT %s AS key, %s AS value, toUInt64(count()) AS samples, %s AS dominant_provider, count() OVER () AS group_count%s FROM (%s) %s GROUP BY key%s ORDER BY value %s, key ASC LIMIT ?%s`,
		col, def.Expr, providerExpr, metricCoverageSQL(name), inner, whereClause(conds), costHavingSQL(name), direction, metricsQuerySettings)

	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return result, fmt.Errorf("failed to query metrics breakdown: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var row MetricsBreakdownRowResult
		dest := []any{&row.Key, &row.Value, &row.RequestCount, &row.Provider, &result.TotalGroups}
		if isCostMetric(name) {
			row.CostCoverage = &MetricCostCoverage{}
			dest = row.CostCoverage.scanTargets(dest)
		}
		if err := rows.Scan(dest...); err != nil {
			return result, fmt.Errorf("failed to scan metrics breakdown row: %w", err)
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return result, fmt.Errorf("error iterating metrics breakdown: %w", err)
	}

	return result, nil
}

// previousWindow is the equally long window that ends where w starts.
func previousWindow(w metricsWindow) metricsWindow {
	length := w.End.Sub(w.Start)
	if length <= 0 {
		length = time.Hour
	}
	return metricsWindow{TenantID: w.TenantID, Start: w.Start.Add(-length), End: w.Start}
}
