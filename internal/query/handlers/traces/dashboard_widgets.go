package traces

import (
	"fmt"
	"regexp"
	"unicode"
	"unicode/utf8"
)

// DashboardWidgetSpec is a widget on a user-built metrics dashboard, in the
// shape the console's built-in Metrics tabs use. It is validated here, next to
// the metric catalog, so a stored widget can only name metrics and dimensions
// the engine answers.
type DashboardWidgetSpec struct {
	ID      string
	Title   string
	Viz     string
	Size    string
	Metrics []string
	GroupBy string
	Limit   int32
	Drill   string
	Stats   []string
	// SortBy is a table's initial ranking metric; empty means its first.
	SortBy string
}

const (
	MaxDashboardWidgets   = 24
	maxWidgetTitleRunes   = 80
	maxTimeseriesMetrics  = 4
	maxStatTiles          = 12
	maxWidgetGroupLimit   = maxSeriesLimit
	dashboardWidgetIDSpec = "1 to 64 letters, digits, '.', '_' or '-'"
)

var dashboardWidgetIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// metricsWithoutHeadline have a time series but no value in the headline
// (GetMetricsDashboard) message, so they cannot be a KPI or a stat tile.
var metricsWithoutHeadline = map[string]bool{
	"llm_avg_latency_ms": true,
}

// derivedStats are stat tiles the console computes from the headline message
// (or, for win_rate, reads from the outcomes API) rather than catalog metrics.
// Keep in step with DerivedStatId in the console's stats.ts.
var derivedStats = map[string]bool{
	"requests_per_min":   true,
	"cost_per_1k_tokens": true,
	"cache_share":        true,
	"win_rate":           true,
}

// ValidateDashboardWidgets checks a dashboard's widget list: the count, unique
// ids, and every widget.
func ValidateDashboardWidgets(widgets []DashboardWidgetSpec) error {
	if len(widgets) > MaxDashboardWidgets {
		return fmt.Errorf("a dashboard can hold at most %d widgets", MaxDashboardWidgets)
	}
	seen := make(map[string]bool, len(widgets))
	for i, w := range widgets {
		if err := ValidateDashboardWidget(w); err != nil {
			return fmt.Errorf("widget %d: %w", i+1, err)
		}
		if seen[w.ID] {
			return fmt.Errorf("widget %d: id %q is used twice", i+1, w.ID)
		}
		seen[w.ID] = true
	}
	return nil
}

// ValidateDashboardWidget checks one widget against the metric catalog.
func ValidateDashboardWidget(w DashboardWidgetSpec) error {
	if !dashboardWidgetIDPattern.MatchString(w.ID) {
		return fmt.Errorf("id must be %s", dashboardWidgetIDSpec)
	}
	if n := utf8.RuneCountInString(w.Title); n == 0 || n > maxWidgetTitleRunes {
		return fmt.Errorf("title must be 1 to %d characters", maxWidgetTitleRunes)
	}
	for _, r := range w.Title {
		if unicode.IsControl(r) {
			return fmt.Errorf("title cannot contain control characters")
		}
	}
	// drill only means something on a KPI or a table; anywhere else it is free
	// text that would be stored and served to every viewer.
	if w.Viz != "kpi" && w.Viz != "table" && w.Drill != "" {
		return fmt.Errorf("drill is only allowed on a kpi or table widget")
	}
	switch w.Size {
	case "", "full", "half", "third", "quarter":
	default:
		return fmt.Errorf("size must be full, half, third or quarter")
	}
	maxLimit := int32(maxWidgetGroupLimit)
	if w.Viz == "table" {
		maxLimit = maxTableLimit
	}
	if w.Limit < 0 || w.Limit > maxLimit {
		return fmt.Errorf("limit must be between 0 and %d", maxLimit)
	}
	if w.SortBy != "" && w.Viz != "table" {
		return fmt.Errorf("sort_by is only allowed on a table widget")
	}

	switch w.Viz {
	case "kpi":
		if err := exactlyOneMetric(w); err != nil {
			return err
		}
		if metricsWithoutHeadline[w.Metrics[0]] {
			return fmt.Errorf("metric %q has no headline value and cannot be a KPI", w.Metrics[0])
		}
		if w.Drill != "" && w.Drill != "errors" {
			return fmt.Errorf(`drill must be "" or "errors"`)
		}
		return noGrouping(w)
	case "timeseries":
		if len(w.Metrics) == 0 || len(w.Metrics) > maxTimeseriesMetrics {
			return fmt.Errorf("a time series shows 1 to %d metrics", maxTimeseriesMetrics)
		}
		for _, m := range w.Metrics {
			if _, err := canonicalMetric(m); err != nil {
				return err
			}
		}
		return noGrouping(w)
	case "grouped", "topn":
		if err := exactlyOneMetric(w); err != nil {
			return err
		}
		if w.GroupBy == "" {
			return fmt.Errorf("a %s widget needs a dimension to group by", w.Viz)
		}
		if err := validateMetricQuery(w.Metrics[0], w.GroupBy); err != nil {
			return err
		}
		if len(w.Stats) > 0 {
			return fmt.Errorf("stats are only allowed on a stat widget")
		}
		return nil
	case "stat":
		if len(w.Metrics) > 0 || w.GroupBy != "" {
			return fmt.Errorf("a stat widget lists its tiles in stats, not metrics")
		}
		if len(w.Stats) == 0 || len(w.Stats) > maxStatTiles {
			return fmt.Errorf("a stat widget shows 1 to %d tiles", maxStatTiles)
		}
		for _, s := range w.Stats {
			if derivedStats[s] {
				continue
			}
			if _, err := canonicalMetric(s); err != nil {
				return fmt.Errorf("unknown stat %q", s)
			}
			if metricsWithoutHeadline[s] {
				return fmt.Errorf("metric %q has no headline value and cannot be a stat tile", s)
			}
		}
		return nil
	case "table":
		if w.Drill != "" && w.Drill != "filter" && w.Drill != "traces" {
			return fmt.Errorf(`a table's drill must be "", "filter" or "traces"`)
		}
		if len(w.Stats) > 0 {
			return fmt.Errorf("stats are only allowed on a stat widget")
		}
		return validateMetricsTable(w.GroupBy, w.Metrics, w.SortBy)
	default:
		return fmt.Errorf("viz must be kpi, timeseries, grouped, topn, stat or table")
	}
}

func exactlyOneMetric(w DashboardWidgetSpec) error {
	if len(w.Metrics) != 1 {
		return fmt.Errorf("a %s widget shows exactly one metric", w.Viz)
	}
	_, err := canonicalMetric(w.Metrics[0])
	return err
}

func noGrouping(w DashboardWidgetSpec) error {
	if w.GroupBy != "" {
		return fmt.Errorf("a %s widget cannot be grouped; use a grouped widget", w.Viz)
	}
	if len(w.Stats) > 0 {
		return fmt.Errorf("stats are only allowed on a stat widget")
	}
	return nil
}
