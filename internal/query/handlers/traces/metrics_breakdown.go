package traces

import (
	"context"
	"fmt"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// MetricsBreakdownHandler queries Top-N metric breakdowns.
type MetricsBreakdownHandler struct {
	conn clickhouse.Conn
}

func NewMetricsBreakdownHandler(conn clickhouse.Conn) *MetricsBreakdownHandler {
	return &MetricsBreakdownHandler{conn: conn}
}

func (h *MetricsBreakdownHandler) QueryType() string {
	return "GetMetricsBreakdown"
}

func (h *MetricsBreakdownHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	breakdownQuery, ok := q.(*MetricsBreakdownQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for MetricsBreakdownHandler")
	}

	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		return MetricsBreakdownResult{Rows: []MetricsBreakdownRowResult{}}, nil
	}

	engineQuery := metricBreakdownQuery{
		Metric:  breakdownQuery.Metric,
		GroupBy: breakdownQuery.GroupBy,
		Limit:   breakdownQuery.Limit,
		Filters: metricsFilters{Models: breakdownQuery.Models, Providers: breakdownQuery.Providers, Environments: breakdownQuery.Environments, Kinds: breakdownQuery.Kinds},
	}
	window := metricsWindow{TenantID: tenantID, Start: breakdownQuery.StartTime, End: breakdownQuery.EndTime}

	current, err := queryBreakdown(ctx, h.conn, window, engineQuery)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to query metrics breakdown")
		return nil, err
	}

	if breakdownQuery.Compare && len(current.Rows) > 0 {
		keys := make([]string, 0, len(current.Rows))
		for _, row := range current.Rows {
			keys = append(keys, row.Key)
		}
		engineQuery.RestrictKeys = keys
		previous, err := queryBreakdown(ctx, h.conn, previousWindow(window), engineQuery)
		if err != nil {
			logger.WithFields("error", err.Error()).Error("failed to query previous metrics breakdown")
			return nil, err
		}
		previousByKey := make(map[string]MetricsBreakdownRowResult, len(previous.Rows))
		for _, row := range previous.Rows {
			previousByKey[row.Key] = row
		}
		for i := range current.Rows {
			prev := previousByKey[current.Rows[i].Key]
			current.Rows[i].PreviousValue = prev.Value
			current.Rows[i].PreviousCostCoverage = prev.CostCoverage
		}
	}

	return current, nil
}
