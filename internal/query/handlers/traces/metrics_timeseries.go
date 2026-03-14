package traces

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// MetricsTimeSeriesHandler queries time-bucketed metric data from otel_traces
type MetricsTimeSeriesHandler struct {
	conn clickhouse.Conn
}

func NewMetricsTimeSeriesHandler(conn clickhouse.Conn) *MetricsTimeSeriesHandler {
	return &MetricsTimeSeriesHandler{conn: conn}
}

func (h *MetricsTimeSeriesHandler) QueryType() string {
	return "GetMetricsTimeSeries"
}

func (h *MetricsTimeSeriesHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	tsQuery, ok := q.(*MetricsTimeSeriesQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for MetricsTimeSeriesHandler")
	}

	tenantID := database.TenantSchemaFromContext(ctx)

	// Determine time bucket function
	var timeBucket string
	switch tsQuery.Granularity {
	case "minute":
		timeBucket = "toStartOfMinute(Timestamp)"
	case "5minute":
		timeBucket = "toStartOfFiveMinutes(Timestamp)"
	case "6hour":
		timeBucket = "toStartOfInterval(Timestamp, INTERVAL 6 HOUR)"
	case "day":
		timeBucket = "toStartOfDay(Timestamp)"
	default:
		timeBucket = "toStartOfHour(Timestamp)"
	}

	// Determine value expression based on metric.
	var innerExpr string
	switch tsQuery.Metric {
	case "request_count":
		innerExpr = "count()"
	case "avg_latency_ms":
		innerExpr = "avg(toInt64(Duration)) / 1e6"
	case "total_cost":
		innerExpr = "sum(greatest(toFloat64OrZero(SpanAttributes['cost.estimated_usd']), toFloat64OrZero(SpanAttributes['llm.cost.total'])))"
	case "error_rate":
		innerExpr = "countIf(StatusCode = 'STATUS_CODE_ERROR') / greatest(count(), 1)"
	case "total_tokens", "tokens":
		innerExpr = "sum(greatest(toInt64OrZero(SpanAttributes['llm.tokens.total']), toInt64OrZero(SpanAttributes['response.total_tokens'])))"
	default:
		innerExpr = "count()"
	}

	// Determine group-by label
	var labelExpr string
	var hasLabel bool
	switch tsQuery.GroupBy {
	case "model":
		labelExpr = "coalesce(nullIf(SpanAttributes['model.served'], ''), nullIf(SpanAttributes['llm.response.model'], ''), nullIf(SpanAttributes['model.requested'], ''), nullIf(SpanAttributes['llm.request.model'], ''))"
		hasLabel = true
	case "provider":
		labelExpr = "if(SpanAttributes['provider'] != '' AND SpanAttributes['provider'] != 'unknown', SpanAttributes['provider'], 'unknown')"
		hasLabel = true
	default:
		labelExpr = "''"
		hasLabel = false
	}

	valueExpr := fmt.Sprintf("CAST(%s AS Float64)", innerExpr)

	var sqlQuery string
	var args []interface{}

	if hasLabel {
		// When grouping by model/provider, search ALL spans in matching traces.
		// Child spans (provider middleware) have accurate provider/model attributes
		// even when root spans had "unknown" provider.

		// Build gateway-span conditions for TraceId scoping (tenant isolation)
		rootConditions := []string{"Timestamp >= ?", "Timestamp <= ?", "SpanName IN ('gateway.chat.completion', 'gateway.embeddings')"}
		rootArgs := []interface{}{tsQuery.StartTime, tsQuery.EndTime}
		if tenantID != "" {
			rootConditions = append(rootConditions, "SpanAttributes['tenant.id'] = ?")
			rootArgs = append(rootArgs, tenantID)
		}
		rootWhere := joinConditions(rootConditions)

		// Main WHERE: time range + TraceId scoped to tenant's traces
		whereConditions := []string{"Timestamp >= ?", "Timestamp <= ?"}
		args = []interface{}{tsQuery.StartTime, tsQuery.EndTime}

		// Scope to traces belonging to this tenant
		whereConditions = append(whereConditions, fmt.Sprintf(
			"TraceId IN (SELECT TraceId FROM otel_traces WHERE %s)", rootWhere))
		args = append(args, rootArgs...)

		// Filter out unknown/empty labels for cleaner results
		if tsQuery.GroupBy == "provider" {
			whereConditions = append(whereConditions,
				"SpanAttributes['provider'] != ''",
				"SpanAttributes['provider'] != 'unknown'")
		} else if tsQuery.GroupBy == "model" {
			whereConditions = append(whereConditions,
				"coalesce(nullIf(SpanAttributes['model.served'], ''), nullIf(SpanAttributes['llm.response.model'], ''), nullIf(SpanAttributes['model.requested'], ''), nullIf(SpanAttributes['llm.request.model'], '')) != ''")
		}

		if len(tsQuery.Models) > 0 {
			placeholders := buildPlaceholders(len(tsQuery.Models))
			whereConditions = append(whereConditions, fmt.Sprintf("(SpanAttributes['model.served'] IN (%s) OR SpanAttributes['llm.response.model'] IN (%s) OR SpanAttributes['model.requested'] IN (%s))", placeholders, placeholders, placeholders))
			for range 3 {
				for _, m := range tsQuery.Models {
					args = append(args, m)
				}
			}
		}

		if len(tsQuery.Providers) > 0 {
			placeholders := buildPlaceholders(len(tsQuery.Providers))
			whereConditions = append(whereConditions, fmt.Sprintf("SpanAttributes['provider'] IN (%s)", placeholders))
			for _, p := range tsQuery.Providers {
				args = append(args, p)
			}
		}

		if len(tsQuery.Environments) > 0 {
			placeholders := buildPlaceholders(len(tsQuery.Environments))
			whereConditions = append(whereConditions, fmt.Sprintf("ResourceAttributes['deployment.environment'] IN (%s)", placeholders))
			for _, e := range tsQuery.Environments {
				args = append(args, e)
			}
		}

		// For request_count with group-by, count gateway spans only to avoid inflation
		if tsQuery.Metric == "request_count" {
			valueExpr = "CAST(countIf(SpanName IN ('gateway.chat.completion', 'gateway.embeddings')) AS Float64)"
		}

		sqlQuery = fmt.Sprintf(`
			SELECT
				%s as period,
				%s as value,
				%s as label
			FROM otel_traces
			WHERE %s
			GROUP BY period, label
			HAVING label != ''
			ORDER BY period ASC, label ASC
		`, timeBucket, valueExpr, labelExpr, joinConditions(whereConditions))
	} else {
		// No group-by: query gateway spans for accurate request-level metrics
		whereConditions := []string{"Timestamp >= ?", "Timestamp <= ?", "SpanName IN ('gateway.chat.completion', 'gateway.embeddings')"}
		args = []interface{}{tsQuery.StartTime, tsQuery.EndTime}

		if tenantID != "" {
			whereConditions = append(whereConditions, "SpanAttributes['tenant.id'] = ?")
			args = append(args, tenantID)
		}

		if len(tsQuery.Models) > 0 {
			placeholders := buildPlaceholders(len(tsQuery.Models))
			whereConditions = append(whereConditions, fmt.Sprintf("(SpanAttributes['model.served'] IN (%s) OR SpanAttributes['llm.response.model'] IN (%s) OR SpanAttributes['model.requested'] IN (%s))", placeholders, placeholders, placeholders))
			for range 3 {
				for _, m := range tsQuery.Models {
					args = append(args, m)
				}
			}
		}

		if len(tsQuery.Providers) > 0 {
			placeholders := buildPlaceholders(len(tsQuery.Providers))
			whereConditions = append(whereConditions, fmt.Sprintf("SpanAttributes['provider'] IN (%s)", placeholders))
			for _, p := range tsQuery.Providers {
				args = append(args, p)
			}
		}

		if len(tsQuery.Environments) > 0 {
			placeholders := buildPlaceholders(len(tsQuery.Environments))
			whereConditions = append(whereConditions, fmt.Sprintf("ResourceAttributes['deployment.environment'] IN (%s)", placeholders))
			for _, e := range tsQuery.Environments {
				args = append(args, e)
			}
		}

		sqlQuery = fmt.Sprintf(`
			SELECT
				%s as period,
				%s as value
			FROM otel_traces
			WHERE %s
			GROUP BY period
			ORDER BY period ASC
		`, timeBucket, valueExpr, joinConditions(whereConditions))
	}

	rows, err := h.conn.Query(ctx, sqlQuery, args...)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to query metrics time series")
		return nil, fmt.Errorf("failed to query metrics time series: %w", err)
	}
	defer rows.Close()

	// Group results by label into separate series
	seriesMap := make(map[string]*MetricsTimeSeriesResult)
	defaultLabel := tsQuery.Metric

	for rows.Next() {
		var period time.Time
		var value float64
		var label string

		if hasLabel {
			if err := rows.Scan(&period, &value, &label); err != nil {
				logger.WithFields("error", err.Error()).Error("failed to scan time series row")
				continue
			}
		} else {
			if err := rows.Scan(&period, &value); err != nil {
				logger.WithFields("error", err.Error()).Error("failed to scan time series row")
				continue
			}
			label = defaultLabel
		}

		if label == "" {
			label = "unknown"
		}

		series, exists := seriesMap[label]
		if !exists {
			series = &MetricsTimeSeriesResult{
				MetricName: label,
				Buckets:    []TimeSeriesBucketResult{},
			}
			seriesMap[label] = series
		}

		series.Buckets = append(series.Buckets, TimeSeriesBucketResult{
			Timestamp: period,
			Value:     value,
			Label:     label,
		})
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating time series: %w", err)
	}

	// Convert map to slice
	results := make([]MetricsTimeSeriesResult, 0, len(seriesMap))
	for _, series := range seriesMap {
		results = append(results, *series)
	}

	// Ensure non-nil
	if results == nil {
		results = []MetricsTimeSeriesResult{}
	}

	return results, nil
}
