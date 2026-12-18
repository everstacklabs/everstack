package traces

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// A metrics table is several metrics side by side for the top groups of one
// dimension: a model leaderboard (requests, cost, error rate, latency, TTFT,
// throughput per model), latency per request kind, cost per trace name. One
// line chart per metric with a series per group stops being readable past
// three groups; a table does not.
//
// Groups are ranked by the sort metric over the window. Then each population
// the requested metrics belong to is read in one grouped pass restricted to
// those groups, so a table costs one ranking query plus one query per
// population, whatever the number of columns.

const (
	defaultTableLimit = 10
	maxTableLimit     = 50
	maxTableMetrics   = 10
)

// metricPresence counts the samples a metric is computed from. A group with
// none has no value for that column (an empty cell), which is different from
// a computed 0. Metrics not listed count every sample of their level.
var metricPresence = map[string]string{
	"ttft_p50":              "countIf(has_ttft)",
	"ttft_p95":              "countIf(has_ttft)",
	"output_tokens_per_sec": "countIf(output_tokens > 0)",
	"avg_agent_turn_ms":     "sum(agent_turns)",
}

func presenceExpr(name string) string {
	if e, ok := metricPresence[name]; ok {
		return e
	}
	return "count()"
}

// MetricsTableQuery requests a metrics table.
type MetricsTableQuery struct {
	query.BaseQuery
	StartTime    time.Time `json:"start_time"`
	EndTime      time.Time `json:"end_time"`
	GroupBy      string    `json:"group_by"`
	Metrics      []string  `json:"metrics"`
	SortBy       string    `json:"sort_by"`
	Ascending    bool      `json:"ascending"`
	Limit        int       `json:"limit"`
	Compare      bool      `json:"compare,omitempty"`
	Models       []string  `json:"models,omitempty"`
	Providers    []string  `json:"providers,omitempty"`
	Environments []string  `json:"environments,omitempty"`
	Kinds        []string  `json:"kinds,omitempty"`
}

func (q MetricsTableQuery) QueryType() string { return "GetMetricsTable" }

func (q MetricsTableQuery) Validate() error {
	if err := validateMetricsWindow(q.StartTime, q.EndTime); err != nil {
		return err
	}
	return validateMetricsTable(q.GroupBy, q.Metrics, q.SortBy)
}

// validateMetricsTable checks a table definition: a dimension, 1 to 10
// distinct catalog metrics that can each be split by it, and a sort metric
// among them.
func validateMetricsTable(groupBy string, metrics []string, sortBy string) error {
	if groupBy == "" {
		return fmt.Errorf("a metrics table needs a group_by dimension")
	}
	if len(metrics) == 0 || len(metrics) > maxTableMetrics {
		return fmt.Errorf("a metrics table shows 1 to %d metrics", maxTableMetrics)
	}
	seen := make(map[string]bool, len(metrics))
	for _, m := range metrics {
		if _, err := canonicalMetric(m); err != nil {
			return err
		}
		if seen[m] {
			return fmt.Errorf("metric %s is listed twice", m)
		}
		seen[m] = true
		if err := validateMetricQuery(m, groupBy); err != nil {
			return err
		}
	}
	if sortBy != "" && !seen[sortBy] {
		return fmt.Errorf("sort_by must be one of the table's metrics")
	}
	return nil
}

// MetricsTableRowResult is one group of a metrics table. Values holds only the
// metrics the group has samples for.
type MetricsTableRowResult struct {
	CostCoverage         *MetricCostCoverage `json:"cost_coverage,omitempty"`
	PreviousCostCoverage *MetricCostCoverage `json:"previous_cost_coverage,omitempty"`
	Key                  string              `json:"key"`
	Provider             string              `json:"provider"`
	Values               map[string]float64  `json:"values"`
	PreviousValues       map[string]float64  `json:"previous_values"`
}

// MetricsTableResult is a metrics table.
type MetricsTableResult struct {
	Metrics     []string                `json:"metrics"`
	Rows        []MetricsTableRowResult `json:"rows"`
	TotalGroups uint64                  `json:"total_groups"`
}

// MetricsTableHandler answers GetMetricsTable.
type MetricsTableHandler struct {
	conn clickhouse.Conn
}

func NewMetricsTableHandler(conn clickhouse.Conn) *MetricsTableHandler {
	return &MetricsTableHandler{conn: conn}
}

func (h *MetricsTableHandler) QueryType() string { return "GetMetricsTable" }

func (h *MetricsTableHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	tq, ok := q.(*MetricsTableQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type for MetricsTableHandler")
	}
	result := MetricsTableResult{Metrics: append([]string{}, tq.Metrics...), Rows: []MetricsTableRowResult{}}

	// Fail closed without a tenant; see metrics_dashboard.go.
	tenantID := database.TenantSchemaFromContext(ctx)
	if tenantID == "" {
		return result, nil
	}

	limit := tq.Limit
	if limit <= 0 {
		limit = defaultTableLimit
	}
	if limit > maxTableLimit {
		limit = maxTableLimit
	}
	sortBy := tq.SortBy
	if sortBy == "" {
		sortBy = tq.Metrics[0]
	}
	filters := metricsFilters{Models: tq.Models, Providers: tq.Providers, Environments: tq.Environments, Kinds: tq.Kinds}
	window := metricsWindow{TenantID: tenantID, Start: tq.StartTime, End: tq.EndTime}

	ranked, err := queryBreakdown(ctx, h.conn, window, metricBreakdownQuery{
		Metric:    sortBy,
		GroupBy:   tq.GroupBy,
		Limit:     limit,
		Filters:   filters,
		Ascending: tq.Ascending,
	})
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to rank metrics table groups")
		return nil, err
	}
	result.TotalGroups = ranked.TotalGroups
	if len(ranked.Rows) == 0 {
		return result, nil
	}
	keys := make([]string, 0, len(ranked.Rows))
	for _, row := range ranked.Rows {
		keys = append(keys, row.Key)
	}

	current, err := queryTableValues(ctx, h.conn, window, tq.GroupBy, tq.Metrics, keys, filters)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("failed to query metrics table")
		return nil, err
	}
	var previous map[string]metricTableValues
	if tq.Compare {
		previous, err = queryTableValues(ctx, h.conn, previousWindow(window), tq.GroupBy, tq.Metrics, keys, filters)
		if err != nil {
			logger.WithFields("error", err.Error()).Error("failed to query previous metrics table")
			return nil, err
		}
	}

	for _, row := range ranked.Rows {
		out := MetricsTableRowResult{Key: row.Key, Provider: row.Provider, Values: current[row.Key].values, CostCoverage: current[row.Key].coverage}
		if out.Values == nil {
			out.Values = map[string]float64{}
		}
		if tq.Compare {
			out.PreviousValues = previous[row.Key].values
			out.PreviousCostCoverage = previous[row.Key].coverage
			if out.PreviousValues == nil {
				out.PreviousValues = map[string]float64{}
			}
		}
		result.Rows = append(result.Rows, out)
	}
	return result, nil
}

type metricTableValues struct {
	values   map[string]float64
	coverage *MetricCostCoverage
}

// queryTableValues reads every metric for the given groups, one grouped query
// per population, and returns values by group then metric. A metric a group
// has no samples for is left out, unless an empty bucket of it is a real 0.
func queryTableValues(ctx context.Context, conn clickhouse.Conn, w metricsWindow, groupBy string, metrics, keys []string, f metricsFilters) (map[string]metricTableValues, error) {
	byLevel := map[metricLevel][]string{}
	for _, m := range metrics {
		_, def, _ := resolveMetric(m)
		byLevel[def.Level] = append(byLevel[def.Level], m)
	}
	levels := make([]metricLevel, 0, len(byLevel))
	for level := range byLevel {
		levels = append(levels, level)
	}
	sort.Slice(levels, func(i, j int) bool { return levels[i] < levels[j] })

	out := map[string]metricTableValues{}
	for _, level := range levels {
		names := byLevel[level]
		col, ok := resolveDimension(level, groupBy)
		if !ok {
			return nil, fmt.Errorf("dimension %s is not available for these metrics", groupBy)
		}
		selects := []string{col + " AS key"}
		withCoverage := false
		for i, name := range names {
			withCoverage = withCoverage || isCostMetric(name)
			_, def, _ := resolveMetric(name)
			selects = append(selects,
				fmt.Sprintf("%s AS v%d", def.Expr, i),
				fmt.Sprintf("toFloat64(%s) AS n%d", presenceExpr(name), i))
		}

		if withCoverage {
			selects = append(selects, costCoverageColumns)
		}
		inner, args := samplesSQL(level, w, selects...)
		conds, filterArgs := f.conditions(level, w)
		args = append(args, filterArgs...)
		conds = append(conds, fmt.Sprintf("%s IN (%s)", col, buildPlaceholders(len(keys))))
		for _, k := range keys {
			args = append(args, k)
		}
		sql := fmt.Sprintf("SELECT %s FROM (%s) %s GROUP BY key%s",
			strings.Join(selects, ", "), inner, whereClause(conds), metricsQuerySettings)

		rows, err := conn.Query(ctx, sql, args...)
		if err != nil {
			return nil, fmt.Errorf("failed to query metrics table: %w", err)
		}
		dest := make([]interface{}, 1+2*len(names))
		var key string
		values := make([]float64, 2*len(names))
		dest[0] = &key
		for i := range values {
			dest[i+1] = &values[i]
		}
		var coverage MetricCostCoverage
		if withCoverage {
			dest = coverage.scanTargets(dest)
		}
		for rows.Next() {
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				return nil, fmt.Errorf("failed to scan metrics table row: %w", err)
			}
			group := out[key]
			if group.values == nil {
				group.values = map[string]float64{}
			}
			if withCoverage {
				rowCoverage := coverage
				group.coverage = &rowCoverage
			}
			out[key] = group
			for i, name := range names {
				_, def, _ := resolveMetric(name)
				value, samples := values[2*i], values[2*i+1]
				if isCostMetric(name) && !coverage.available(name) {
					continue
				}
				if samples > 0 || def.ZeroFilled {
					group.values[name] = value
				}
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, fmt.Errorf("error iterating metrics table: %w", err)
		}
	}
	return out, nil
}
