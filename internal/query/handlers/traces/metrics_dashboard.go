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

	whereConditions := []string{"Timestamp >= ?", "Timestamp <= ?"}
	args := []interface{}{dashQuery.StartTime, dashQuery.EndTime}

	if tenantID != "" {
		whereConditions = append(whereConditions, "SpanAttributes['tenant.id'] = ?")
		args = append(args, tenantID)
	}

	// Only count root spans for request-level metrics
	whereConditions = append(whereConditions, "ParentSpanId = ''")

	if len(dashQuery.Models) > 0 {
		placeholders := buildPlaceholders(len(dashQuery.Models))
		whereConditions = append(whereConditions, fmt.Sprintf("(SpanAttributes['llm.model'] IN (%s) OR SpanAttributes['model.served'] IN (%s) OR SpanAttributes['model.requested'] IN (%s))", placeholders, placeholders, placeholders))
		for _, m := range dashQuery.Models {
			args = append(args, m)
		}
		for _, m := range dashQuery.Models {
			args = append(args, m)
		}
		for _, m := range dashQuery.Models {
			args = append(args, m)
		}
	}

	if len(dashQuery.Providers) > 0 {
		placeholders := buildPlaceholders(len(dashQuery.Providers))
		whereConditions = append(whereConditions, fmt.Sprintf("SpanAttributes['provider'] IN (%s)", placeholders))
		for _, p := range dashQuery.Providers {
			args = append(args, p)
		}
	}

	if len(dashQuery.Environments) > 0 {
		placeholders := buildPlaceholders(len(dashQuery.Environments))
		whereConditions = append(whereConditions, fmt.Sprintf("ResourceAttributes['deployment.environment'] IN (%s)", placeholders))
		for _, e := range dashQuery.Environments {
			args = append(args, e)
		}
	}

	sqlQuery := fmt.Sprintf(`
		SELECT
			count() as total_requests,
			avg(toInt64(Duration)) / 1e6 as avg_latency_ms,
			sum(toFloat64OrZero(SpanAttributes['cost.estimated_usd'])) as total_cost,
			countIf(lower(StatusCode) = 'error') / greatest(count(), 1) as error_rate,
			sum(toInt64OrZero(SpanAttributes['llm.tokens.total'])) as total_tokens,
			sum(toInt64OrZero(SpanAttributes['llm.tokens.input'])) as total_input_tokens,
			sum(toInt64OrZero(SpanAttributes['llm.tokens.output'])) as total_output_tokens,
			uniq(coalesce(nullIf(SpanAttributes['llm.model'], ''), nullIf(SpanAttributes['model.served'], ''), nullIf(SpanAttributes['model.requested'], ''))) as unique_models,
			uniq(SpanAttributes['provider']) as unique_providers
		FROM otel_traces
		WHERE %s
	`, joinConditions(whereConditions))

	rows, err := h.conn.Query(ctx, sqlQuery, args...)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to query metrics dashboard")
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
			&result.UniqueModels,
			&result.UniqueProviders,
		); err != nil {
			logger.WithFields("error", err.Error()).Error("failed to scan metrics dashboard row")
			return nil, fmt.Errorf("failed to scan metrics dashboard: %w", err)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating metrics dashboard: %w", err)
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
