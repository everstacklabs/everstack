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
	case "day":
		timeBucket = "toStartOfDay(Timestamp)"
	default:
		timeBucket = "toStartOfHour(Timestamp)"
	}

	// Determine value expression based on metric.
	// All expressions are wrapped with CAST(... AS Float64) so the ClickHouse
	// driver returns Float64 for every metric, allowing a single float64 scan target.
	var innerExpr string
	switch tsQuery.Metric {
	case "request_count":
		innerExpr = "count()"
	case "avg_latency_ms":
		innerExpr = "avg(toInt64(Duration)) / 1e6"
	case "total_cost":
		innerExpr = "sum(toFloat64OrZero(SpanAttributes['cost.estimated_usd']))"
	case "error_rate":
		innerExpr = "countIf(lower(StatusCode) = 'error') / greatest(count(), 1)"
	case "tokens":
		innerExpr = "sum(toInt64OrZero(SpanAttributes['llm.tokens.total']))"
	default:
		innerExpr = "count()"
	}
	valueExpr := fmt.Sprintf("CAST(%s AS Float64)", innerExpr)

	// Determine group-by label
	var labelExpr string
	var hasLabel bool
	switch tsQuery.GroupBy {
	case "model":
		labelExpr = "coalesce(nullIf(SpanAttributes['llm.model'], ''), nullIf(SpanAttributes['model.served'], ''), nullIf(SpanAttributes['model.requested'], ''))"
		hasLabel = true
	case "provider":
		labelExpr = "SpanAttributes['provider']"
		hasLabel = true
	default:
		labelExpr = "''"
		hasLabel = false
	}

	// Build WHERE
	whereConditions := []string{"Timestamp >= ?", "Timestamp <= ?", "ParentSpanId = ''"}
	args := []interface{}{tsQuery.StartTime, tsQuery.EndTime}

	if tenantID != "" {
		whereConditions = append(whereConditions, "SpanAttributes['tenant.id'] = ?")
		args = append(args, tenantID)
	}

	if len(tsQuery.Models) > 0 {
		placeholders := buildPlaceholders(len(tsQuery.Models))
		whereConditions = append(whereConditions, fmt.Sprintf("(SpanAttributes['llm.model'] IN (%s) OR SpanAttributes['model.served'] IN (%s) OR SpanAttributes['model.requested'] IN (%s))", placeholders, placeholders, placeholders))
		for _, m := range tsQuery.Models {
			args = append(args, m)
		}
		for _, m := range tsQuery.Models {
			args = append(args, m)
		}
		for _, m := range tsQuery.Models {
			args = append(args, m)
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

	// Build query with optional label grouping
	var sqlQuery string
	if hasLabel {
		sqlQuery = fmt.Sprintf(`
			SELECT
				%s as period,
				%s as value,
				%s as label
			FROM otel_traces
			WHERE %s
			GROUP BY period, label
			ORDER BY period ASC, label ASC
		`, timeBucket, valueExpr, labelExpr, joinConditions(whereConditions))
	} else {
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
