package traces

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// MetricsTimeSeriesHandler returns time-bucketed metric data for charts.
type MetricsTimeSeriesHandler struct {
	conn clickhouse.Conn
}

func NewMetricsTimeSeriesHandler(conn clickhouse.Conn) *MetricsTimeSeriesHandler {
	return &MetricsTimeSeriesHandler{conn: conn}
}

func (h *MetricsTimeSeriesHandler) QueryType() string {
	return "GetMetricsTimeSeries"
}

const (
	defaultSeriesLimit = 8
	maxSeriesLimit     = 25
)

func (h *MetricsTimeSeriesHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	tsQuery, ok := q.(*MetricsTimeSeriesQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for MetricsTimeSeriesHandler")
	}

	_, def, ok := resolveMetric(tsQuery.Metric)
	if !ok {
		return nil, fmt.Errorf("invalid metric: %s", tsQuery.Metric)
	}
	step := resolveBucketStep(tsQuery.Granularity, tsQuery.EndTime.Sub(tsQuery.StartTime))
	result := MetricsTimeSeriesCompareResult{
		Current:     []MetricsTimeSeriesResult{},
		Previous:    []MetricsTimeSeriesResult{},
		Granularity: step.Name,
		ZeroFilled:  def.ZeroFilled,
		Compared:    tsQuery.Compare,
	}

	// Fail closed without a tenant; see metrics_dashboard.go.
	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		return result, nil
	}

	limit := tsQuery.Limit
	if limit <= 0 {
		limit = defaultSeriesLimit
	}
	if limit > maxSeriesLimit {
		limit = maxSeriesLimit
	}
	seriesQuery := metricSeriesQuery{
		Metric:  tsQuery.Metric,
		GroupBy: tsQuery.GroupBy,
		Step:    step,
		Limit:   limit,
		Filters: metricsFilters{Models: tsQuery.Models, Providers: tsQuery.Providers, Environments: tsQuery.Environments, Kinds: tsQuery.Kinds},
	}

	window := metricsWindow{TenantID: tenantID, Start: tsQuery.StartTime, End: tsQuery.EndTime}
	current, err := querySeries(ctx, h.conn, window, seriesQuery)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to query metrics time series")
		return nil, err
	}
	result.Current = current

	if tsQuery.Compare {
		previous, err := querySeries(ctx, h.conn, previousWindow(window), seriesQuery)
		if err != nil {
			logger.WithFields("error", err.Error()).Error("failed to query previous metrics time series")
			return nil, err
		}
		result.Previous = previous
	}
	return result, nil
}
