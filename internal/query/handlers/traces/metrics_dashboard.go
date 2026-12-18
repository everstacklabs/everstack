package traces

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// MetricsDashboardHandler returns the headline KPIs for the Metrics page.
type MetricsDashboardHandler struct {
	conn clickhouse.Conn
}

func NewMetricsDashboardHandler(conn clickhouse.Conn) *MetricsDashboardHandler {
	return &MetricsDashboardHandler{conn: conn}
}

func (h *MetricsDashboardHandler) QueryType() string {
	return "GetMetricsDashboard"
}

func (h *MetricsDashboardHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	dashQuery, ok := q.(*MetricsDashboardQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for MetricsDashboardHandler")
	}

	// tenant_id from context is mandatory: without it there is nothing to
	// scope the read to, so answer with an empty dashboard rather than every
	// tenant's.
	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		if dashQuery.Compare {
			return MetricsDashboardCompareResult{}, nil
		}
		return MetricsDashboardResult{}, nil
	}

	window := metricsWindow{TenantID: tenantID, Start: dashQuery.StartTime, End: dashQuery.EndTime}
	current, err := h.queryWindow(ctx, dashQuery, window)
	if err != nil {
		return nil, err
	}
	if !dashQuery.Compare {
		return current, nil
	}

	previous, err := h.queryWindow(ctx, dashQuery, previousWindow(window))
	if err != nil {
		return nil, err
	}
	return MetricsDashboardCompareResult{Current: current, Previous: previous}, nil
}

// dashboardRequestColumns and dashboardLLMCallColumns are the aggregates the
// dashboard reads from each population, one pass per population.
var dashboardRequestColumns = map[string]string{
	"request_count":    requestMetrics["request_count"].Expr,
	"error_count":      requestMetrics["error_count"].Expr,
	"error_rate":       requestMetrics["error_rate"].Expr,
	"avg_latency_ms":   requestMetrics["avg_latency_ms"].Expr,
	"p50_latency_ms":   requestMetrics["p50_latency_ms"].Expr,
	"p95_latency_ms":   requestMetrics["p95_latency_ms"].Expr,
	"p99_latency_ms":   requestMetrics["p99_latency_ms"].Expr,
	"total_cost":       requestMetrics["total_cost"].Expr,
	"priced_spans":     "toFloat64(sum(priced_spans))",
	"unpriced_spans":   "toFloat64(sum(unpriced_spans))",
	"total_tokens":     requestMetrics["total_tokens"].Expr,
	"input_tokens":     requestMetrics["input_tokens"].Expr,
	"output_tokens":    requestMetrics["output_tokens"].Expr,
	"cached_tokens":    requestMetrics["cached_tokens"].Expr,
	"reasoning_tokens": requestMetrics["reasoning_tokens"].Expr,
	"active_users":     requestMetrics["active_users"].Expr,
	"active_sessions":  requestMetrics["active_sessions"].Expr,
	"agent_turn_count": requestMetrics["agent_turn_count"].Expr,
	"avg_agent_turn":   requestMetrics["avg_agent_turn_ms"].Expr,
	"unique_models":    "toFloat64(uniqExactIf(model, model != ''))",
	"unique_providers": "toFloat64(uniqExactIf(provider, provider != ''))",
}

var dashboardLLMCallColumns = map[string]string{
	"llm_call_count":        llmCallMetrics["llm_call_count"].Expr,
	"llm_error_count":       llmCallMetrics["llm_error_count"].Expr,
	"llm_error_rate":        llmCallMetrics["llm_error_rate"].Expr,
	"llm_p50_latency_ms":    llmCallMetrics["llm_p50_latency_ms"].Expr,
	"llm_p95_latency_ms":    llmCallMetrics["llm_p95_latency_ms"].Expr,
	"ttft_p50":              llmCallMetrics["ttft_p50"].Expr,
	"ttft_p95":              llmCallMetrics["ttft_p95"].Expr,
	"ttft_samples":          "toFloat64(countIf(has_ttft))",
	"output_tokens_per_sec": llmCallMetrics["output_tokens_per_sec"].Expr,
}

func (h *MetricsDashboardHandler) queryWindow(ctx context.Context, dashQuery *MetricsDashboardQuery, window metricsWindow) (MetricsDashboardResult, error) {
	filters := metricsFilters{Models: dashQuery.Models, Providers: dashQuery.Providers, Environments: dashQuery.Environments, Kinds: dashQuery.Kinds}

	req, err := queryTotals(ctx, h.conn, levelRequest, window, filters, dashboardRequestColumns)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to query metrics dashboard requests")
		return MetricsDashboardResult{}, fmt.Errorf("failed to query metrics dashboard: %w", err)
	}
	llm, err := queryTotals(ctx, h.conn, levelLLMCall, window, filters, dashboardLLMCallColumns)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to query metrics dashboard LLM calls")
		return MetricsDashboardResult{}, fmt.Errorf("failed to query metrics dashboard: %w", err)
	}

	return MetricsDashboardResult{
		TotalRequests:        uint64(req["request_count"]),
		TotalErrors:          uint64(req["error_count"]),
		ErrorRate:            req["error_rate"],
		AvgLatencyMs:         req["avg_latency_ms"],
		P50LatencyMs:         req["p50_latency_ms"],
		P95LatencyMs:         req["p95_latency_ms"],
		P99LatencyMs:         req["p99_latency_ms"],
		TotalCost:            req["total_cost"],
		PricedSpanCount:      uint64(req["priced_spans"]),
		UnpricedSpanCount:    uint64(req["unpriced_spans"]),
		TotalInputTokens:     int64(req["input_tokens"]),
		TotalOutputTokens:    int64(req["output_tokens"]),
		TotalTokens:          int64(req["total_tokens"]),
		TotalCachedTokens:    int64(req["cached_tokens"]),
		TotalReasoningTokens: int64(req["reasoning_tokens"]),
		ActiveUsers:          uint64(req["active_users"]),
		ActiveSessions:       uint64(req["active_sessions"]),
		TotalAgentTurns:      uint64(req["agent_turn_count"]),
		AvgAgentTurnMs:       req["avg_agent_turn"],
		UniqueModels:         uint64(req["unique_models"]),
		UniqueProviders:      uint64(req["unique_providers"]),
		TotalLLMCalls:        uint64(llm["llm_call_count"]),
		TotalLLMErrors:       uint64(llm["llm_error_count"]),
		LLMErrorRate:         llm["llm_error_rate"],
		LLMP50LatencyMs:      llm["llm_p50_latency_ms"],
		LLMP95LatencyMs:      llm["llm_p95_latency_ms"],
		TtftP50Ms:            llm["ttft_p50"],
		TtftP95Ms:            llm["ttft_p95"],
		TtftSamples:          uint64(llm["ttft_samples"]),
		OutputTokensPerSec:   llm["output_tokens_per_sec"],
	}, nil
}

// buildPlaceholders returns comma-separated "?" placeholders
func buildPlaceholders(count int) string {
	if count <= 0 {
		return ""
	}
	result := "?"
	for i := 1; i < count; i++ {
		result += ", ?"
	}
	return result
}
