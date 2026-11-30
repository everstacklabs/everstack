package traces

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// builtinWidget is a widget spec as the console's TAB_WIDGETS writes it.
type builtinWidget struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Viz     string   `json:"viz"`
	Size    string   `json:"size"`
	Metric  string   `json:"metric"`
	Metrics []string `json:"metrics"`
	GroupBy string   `json:"groupBy"`
	Limit   int32    `json:"limit"`
	Drill   string   `json:"drill"`
	Stats   []string `json:"stats"`
	SortBy  string   `json:"sortBy"`
}

// Every built-in Metrics tab must pass the server's widget validation, or
// cloning that tab into a custom dashboard would fail to save. The fixture is
// written from the console's TAB_WIDGETS, and a console test fails when the
// two drift (apps/admin/src/components/observability/metrics/widgets.test.ts).
func TestBuiltinTabsAreValidDashboards(t *testing.T) {
	raw, err := os.ReadFile("testdata/builtin_dashboard_widgets.json")
	if err != nil {
		t.Fatal(err)
	}
	var tabs map[string][]builtinWidget
	if err := json.Unmarshal(raw, &tabs); err != nil {
		t.Fatal(err)
	}
	if len(tabs) == 0 {
		t.Fatal("fixture has no tabs")
	}
	for tab, widgets := range tabs {
		specs := make([]DashboardWidgetSpec, 0, len(widgets))
		for _, w := range widgets {
			metrics := w.Metrics
			if w.Metric != "" {
				metrics = []string{w.Metric}
			}
			specs = append(specs, DashboardWidgetSpec{ID: w.ID, Title: w.Title, Viz: w.Viz, Size: w.Size, Metrics: metrics, GroupBy: w.GroupBy, Limit: w.Limit, Drill: w.Drill, Stats: w.Stats, SortBy: w.SortBy})
		}
		if err := ValidateDashboardWidgets(specs); err != nil {
			t.Fatalf("built-in tab %q is not a valid dashboard: %v", tab, err)
		}
	}
}

func TestValidateDashboardWidget(t *testing.T) {
	ok := []DashboardWidgetSpec{
		{ID: "a", Title: "Requests", Viz: "kpi", Metrics: []string{"request_count"}, Drill: "errors"},
		{ID: "b", Title: "Latency", Viz: "timeseries", Size: "half", Metrics: []string{"p50_latency_ms", "p95_latency_ms", "llm_avg_latency_ms"}},
		{ID: "c", Title: "Errors by type", Viz: "topn", Metrics: []string{"llm_error_count"}, GroupBy: "error_type", Limit: 10},
		{ID: "d", Title: "Cost by kind", Viz: "grouped", Metrics: []string{"total_cost"}, GroupBy: "kind"},
		{ID: "e", Title: "Stats", Viz: "stat", Stats: []string{"win_rate", "requests_per_min", "ttft_p95"}},
		{ID: "f", Title: "Models", Viz: "table", Size: "quarter", Metrics: []string{"request_count", "total_cost", "llm_p95_latency_ms"}, GroupBy: "model", SortBy: "total_cost", Limit: 50, Drill: "filter"},
	}
	for _, w := range ok {
		if err := ValidateDashboardWidget(w); err != nil {
			t.Fatalf("%s rejected: %v", w.ID, err)
		}
	}
	bad := map[string]DashboardWidgetSpec{
		"bad id":                  {ID: "a b", Title: "t", Viz: "kpi", Metrics: []string{"request_count"}},
		"empty title":             {ID: "a", Viz: "kpi", Metrics: []string{"request_count"}},
		"long title":              {ID: "a", Title: strings.Repeat("x", 81), Viz: "kpi", Metrics: []string{"request_count"}},
		"unknown viz":             {ID: "a", Title: "t", Viz: "pie", Metrics: []string{"request_count"}},
		"bad size":                {ID: "a", Title: "t", Viz: "kpi", Size: "huge", Metrics: []string{"request_count"}},
		"alias metric":            {ID: "a", Title: "t", Viz: "kpi", Metrics: []string{"requests"}},
		"kpi without headline":    {ID: "a", Title: "t", Viz: "kpi", Metrics: []string{"llm_avg_latency_ms"}},
		"kpi two metrics":         {ID: "a", Title: "t", Viz: "kpi", Metrics: []string{"request_count", "error_count"}},
		"kpi grouped":             {ID: "a", Title: "t", Viz: "kpi", Metrics: []string{"request_count"}, GroupBy: "model"},
		"kpi bad drill":           {ID: "a", Title: "t", Viz: "kpi", Metrics: []string{"request_count"}, Drill: "anything"},
		"timeseries five metrics": {ID: "a", Title: "t", Viz: "timeseries", Metrics: []string{"request_count", "error_count", "total_cost", "total_tokens", "input_tokens"}},
		"grouped no dimension":    {ID: "a", Title: "t", Viz: "grouped", Metrics: []string{"request_count"}},
		"dimension wrong level":   {ID: "a", Title: "t", Viz: "topn", Metrics: []string{"request_count"}, GroupBy: "status_code"},
		"unknown dimension":       {ID: "a", Title: "t", Viz: "topn", Metrics: []string{"request_count"}, GroupBy: "SpanAttributes['x']"},
		"limit too high":          {ID: "a", Title: "t", Viz: "topn", Metrics: []string{"request_count"}, GroupBy: "model", Limit: 26},
		"stat unknown":            {ID: "a", Title: "t", Viz: "stat", Stats: []string{"nope"}},
		"stat without headline":   {ID: "a", Title: "t", Viz: "stat", Stats: []string{"llm_avg_latency_ms"}},
		"stat with metrics":       {ID: "a", Title: "t", Viz: "stat", Metrics: []string{"request_count"}, Stats: []string{"request_count"}},
		"table wrong level":       {ID: "a", Title: "t", Viz: "table", Metrics: []string{"request_count", "llm_call_count"}, GroupBy: "kind"},
		"table sort not a column": {ID: "a", Title: "t", Viz: "table", Metrics: []string{"request_count"}, GroupBy: "model", SortBy: "total_cost"},
		"table bad drill":         {ID: "a", Title: "t", Viz: "table", Metrics: []string{"request_count"}, GroupBy: "model", Drill: "anything"},
		"sort_by outside table":   {ID: "a", Title: "t", Viz: "topn", Metrics: []string{"request_count"}, GroupBy: "model", SortBy: "request_count"},
		"drill outside kpi":       {ID: "a", Title: "t", Viz: "stat", Stats: []string{"request_count"}, Drill: strings.Repeat("x", 1<<20)},
		"control char in title":   {ID: "a", Title: "a\x00b", Viz: "kpi", Metrics: []string{"request_count"}},
	}
	for name, w := range bad {
		if err := ValidateDashboardWidget(w); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	many := make([]DashboardWidgetSpec, MaxDashboardWidgets+1)
	for i := range many {
		many[i] = DashboardWidgetSpec{ID: string(rune('a'+i%26)) + string(rune('a'+i/26)), Title: "t", Viz: "kpi", Metrics: []string{"request_count"}}
	}
	if err := ValidateDashboardWidgets(many); err == nil {
		t.Fatal("too many widgets accepted")
	}
}
