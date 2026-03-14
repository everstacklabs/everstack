package traces

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// MetricsDashboardHandler queries aggregated dashboard KPIs from otel_traces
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

	tenantID := database.TenantSchemaFromContext(ctx)

	// Base conditions (shared by root-span query and all-spans discovery query)
	baseConditions := []string{"Timestamp >= ?", "Timestamp <= ?"}
	baseArgs := []interface{}{dashQuery.StartTime, dashQuery.EndTime}

	if tenantID != "" {
		baseConditions = append(baseConditions, "SpanAttributes['tenant.id'] = ?")
		baseArgs = append(baseArgs, tenantID)
	}

	// Gateway-span conditions for request-level KPIs.
	// Filter by SpanName to only match the gateway-level span (one per request).
	// model.requested is also set on child spans (model resolution, agents) so
	// filtering on that attribute alone would double-count requests.
	rootConditions := make([]string, len(baseConditions))
	copy(rootConditions, baseConditions)
	rootConditions = append(rootConditions, "SpanName IN ('gateway.chat.completion', 'gateway.embeddings')")
	rootArgs := make([]interface{}, len(baseArgs))
	copy(rootArgs, baseArgs)

	if len(dashQuery.Models) > 0 {
		placeholders := buildPlaceholders(len(dashQuery.Models))
		rootConditions = append(rootConditions, fmt.Sprintf("(SpanAttributes['model.served'] IN (%s) OR SpanAttributes['llm.response.model'] IN (%s) OR SpanAttributes['model.requested'] IN (%s))", placeholders, placeholders, placeholders))
		for range 3 {
			for _, m := range dashQuery.Models {
				rootArgs = append(rootArgs, m)
			}
		}
	}

	if len(dashQuery.Providers) > 0 {
		placeholders := buildPlaceholders(len(dashQuery.Providers))
		rootConditions = append(rootConditions, fmt.Sprintf("SpanAttributes['provider'] IN (%s)", placeholders))
		for _, p := range dashQuery.Providers {
			rootArgs = append(rootArgs, p)
		}
	}

	if len(dashQuery.Environments) > 0 {
		placeholders := buildPlaceholders(len(dashQuery.Environments))
		rootConditions = append(rootConditions, fmt.Sprintf("ResourceAttributes['deployment.environment'] IN (%s)", placeholders))
		for _, e := range dashQuery.Environments {
			rootArgs = append(rootArgs, e)
		}
	}

	rootWhere := joinConditions(rootConditions)

	// Query 1: Main KPIs from root spans
	kpiSQL := fmt.Sprintf(`
		SELECT
			count() as total_requests,
			avg(toInt64(Duration)) / 1e6 as avg_latency_ms,
			sum(greatest(
				toFloat64OrZero(SpanAttributes['cost.estimated_usd']),
				toFloat64OrZero(SpanAttributes['llm.cost.total'])
			)) as total_cost,
			countIf(StatusCode = 'STATUS_CODE_ERROR') / greatest(count(), 1) as error_rate,
			sum(greatest(
				toInt64OrZero(SpanAttributes['llm.tokens.total']),
				toInt64OrZero(SpanAttributes['response.total_tokens'])
			)) as total_tokens,
			sum(greatest(
				toInt64OrZero(SpanAttributes['llm.tokens.input']),
				toInt64OrZero(SpanAttributes['response.prompt_tokens'])
			)) as total_input_tokens,
			sum(greatest(
				toInt64OrZero(SpanAttributes['llm.tokens.output']),
				toInt64OrZero(SpanAttributes['response.completion_tokens'])
			)) as total_output_tokens
		FROM otel_traces
		WHERE %s
	`, rootWhere)

	rows, err := h.conn.Query(ctx, kpiSQL, rootArgs...)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to query metrics dashboard KPIs")
		return nil, fmt.Errorf("failed to query metrics dashboard: %w", err)
	}
	defer rows.Close()

	result := MetricsDashboardResult{}
	if rows.Next() {
		if err := rows.Scan(
			&result.TotalRequests,
			&result.AvgLatencyMs,
			&result.TotalCost,
			&result.ErrorRate,
			&result.TotalTokens,
			&result.TotalInputTokens,
			&result.TotalOutputTokens,
		); err != nil {
			logger.WithFields("error", err.Error()).Error("failed to scan metrics dashboard KPI row")
			return nil, fmt.Errorf("failed to scan metrics dashboard: %w", err)
		}
	}
	rows.Close()

	// Query 2: Unique models and providers from ALL spans in matching traces.
	// Child spans (provider middleware) have accurate provider and model attrs
	// even when root spans had "unknown" provider due to mapper issues.
	discoverySQL := fmt.Sprintf(`
		SELECT
			uniq(coalesce(
				nullIf(SpanAttributes['model.served'], ''),
				nullIf(SpanAttributes['llm.response.model'], ''),
				nullIf(SpanAttributes['model.requested'], ''),
				nullIf(SpanAttributes['llm.request.model'], '')
			)) as unique_models,
			uniqIf(
				SpanAttributes['provider'],
				SpanAttributes['provider'] != '' AND SpanAttributes['provider'] != 'unknown'
			) as unique_providers
		FROM otel_traces
		WHERE Timestamp >= ? AND Timestamp <= ?
		  AND TraceId IN (
			SELECT TraceId FROM otel_traces WHERE %s
		  )
	`, rootWhere)

	// Args: [startTime, endTime] for outer WHERE + rootArgs for inner subquery
	discoveryArgs := []interface{}{dashQuery.StartTime, dashQuery.EndTime}
	discoveryArgs = append(discoveryArgs, rootArgs...)

	dRows, err := h.conn.Query(ctx, discoverySQL, discoveryArgs...)
	if err != nil {
		logger.WithFields("error", err.Error()).Warn("failed to query metrics dashboard discovery, falling back")
		// Non-fatal: leave models/providers at 0
	} else {
		defer dRows.Close()
		if dRows.Next() {
			if err := dRows.Scan(&result.UniqueModels, &result.UniqueProviders); err != nil {
				logger.WithFields("error", err.Error()).Warn("failed to scan metrics dashboard discovery row")
			}
		}
	}

	return result, nil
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
