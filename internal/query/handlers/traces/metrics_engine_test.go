package traces

import (
	"strings"
	"testing"
	"time"
)

func TestResolveMetric_AliasesAndLevels(t *testing.T) {
	for alias, want := range map[string]string{"requests": "request_count", "errors": "error_count", "cost": "total_cost", "tokens": "total_tokens"} {
		name, def, ok := resolveMetric(alias)
		if !ok || name != want || def.Level != levelRequest {
			t.Fatalf("resolveMetric(%q) = %q level %d ok %v, want %q on the request level", alias, name, def.Level, ok, want)
		}
	}
	if _, def, ok := resolveMetric("ttft_p95"); !ok || def.Level != levelLLMCall {
		t.Fatal("ttft_p95 should resolve on the LLM-call level")
	}
	if _, _, ok := resolveMetric("nope"); ok {
		t.Fatal("unknown metric resolved")
	}
}

// A metric name must not exist on both levels: resolveMetric would silently
// pick the request one and the LLM-call definition would be unreachable.
func TestMetricCatalog_NamesAreUniqueAcrossLevels(t *testing.T) {
	for name := range llmCallMetrics {
		if _, dup := requestMetrics[name]; dup {
			t.Fatalf("metric %q is defined on both levels", name)
		}
	}
	for alias, target := range metricAliases {
		if _, _, ok := resolveMetric(target); !ok {
			t.Fatalf("alias %q points at unknown metric %q", alias, target)
		}
	}
}

// "Other" only makes sense when groups add up, and adding up implies an empty
// bucket is a real zero.
func TestMetricCatalog_SummableImpliesZeroFilled(t *testing.T) {
	for _, catalog := range []map[string]metricDef{requestMetrics, llmCallMetrics} {
		for name, def := range catalog {
			if def.Summable && !def.ZeroFilled {
				t.Fatalf("metric %q is summable but not zero-filled", name)
			}
		}
	}
}

func TestResolveBucketStep_CoarsensToFitBucketCap(t *testing.T) {
	cases := []struct {
		granularity string
		window      time.Duration
		want        string
	}{
		{"minute", 15 * time.Minute, "minute"},
		{"minute", 12 * time.Hour, "minute"},    // 720 buckets
		{"minute", 24 * time.Hour, "5minute"},   // 1440 one-minute buckets is too many
		{"minute", 30 * 24 * time.Hour, "hour"}, // 720 hourly buckets
		{"hour", 30 * 24 * time.Hour, "hour"},
		{"", 24 * time.Hour, "hour"},
		{"bogus", 24 * time.Hour, "hour"},
		{"day", time.Hour, "day"}, // never refined, only coarsened
	}
	for _, tc := range cases {
		if got := resolveBucketStep(tc.granularity, tc.window).Name; got != tc.want {
			t.Fatalf("resolveBucketStep(%q, %s) = %q, want %q", tc.granularity, tc.window, got, tc.want)
		}
	}
}

func TestBucketStarts_AlignToUTCAndCoverTheWindow(t *testing.T) {
	start := time.Date(2026, 11, 20, 10, 20, 0, 0, time.UTC)
	end := time.Date(2026, 11, 20, 13, 0, 0, 0, time.UTC)
	hours := bucketSteps[3].bucketStarts(start, end)
	if len(hours) != 3 || !hours[0].Equal(time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)) || !hours[2].Equal(time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("hour buckets = %v, want 10:00, 11:00, 12:00 (the 13:00 bucket starts at the exclusive end)", hours)
	}
	// A non-UTC input must still produce UTC-midnight day buckets.
	loc := time.FixedZone("UTC-5", -5*3600)
	days := bucketSteps[5].bucketStarts(time.Date(2026, 11, 20, 22, 0, 0, 0, loc), time.Date(2026, 11, 21, 22, 0, 0, 0, loc))
	if len(days) != 2 || !days[0].Equal(time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("day buckets = %v, want UTC midnights starting 2026-11-21", days)
	}
}

// The window is half-open so the comparison window never shares a sample with
// the current one.
func TestMetricsWindow_HalfOpenAndPreviousAbuts(t *testing.T) {
	end := time.Date(2026, 11, 20, 13, 0, 0, 0, time.UTC)
	w := metricsWindow{TenantID: "t", Start: end.Add(-3 * time.Hour), End: end}
	where, args := w.where()
	if !strings.Contains(where, "Timestamp >= ? AND Timestamp < ?") {
		t.Fatalf("window predicate is not half-open: %s", where)
	}
	if len(args) != 4 {
		t.Fatalf("window binds %d args, want tenant twice + start + end", len(args))
	}
	prev := previousWindow(w)
	if !prev.End.Equal(w.Start) || prev.End.Sub(prev.Start) != 3*time.Hour {
		t.Fatalf("previous window = [%s, %s), want the 3h ending at %s", prev.Start, prev.End, w.Start)
	}
}

// The sample subqueries are inlined and re-used; a stray placeholder beyond
// the window's own would shift every later bound argument.
func TestSamplesSQL_PlaceholdersMatchArgs(t *testing.T) {
	w := metricsWindow{TenantID: "t", Start: time.Unix(0, 0), End: time.Unix(3600, 0)}
	for _, level := range []metricLevel{levelRequest, levelLLMCall} {
		sql, args := samplesSQL(level, w)
		if n := strings.Count(sql, "?"); n != len(args) {
			t.Fatalf("level %d subquery has %d placeholders but %d args", level, n, len(args))
		}
	}
}

// The bucket list is built in memory for every series, so the window a caller
// may ask for has to be bounded: ClickHouse retention bounds the scan, nothing
// else bounds the response.
func TestMetricsQueries_RejectOversizedWindow(t *testing.T) {
	end := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	huge := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)
	year := end.Add(-365 * 24 * time.Hour)

	if err := (&MetricsDashboardQuery{StartTime: huge, EndTime: end}).Validate(); err == nil {
		t.Fatal("dashboard accepted a window of two thousand years")
	}
	if err := (&MetricsTimeSeriesQuery{StartTime: huge, EndTime: end, Metric: "request_count"}).Validate(); err == nil {
		t.Fatal("time series accepted a window of two thousand years")
	}
	if err := (&MetricsBreakdownQuery{StartTime: huge, EndTime: end, Metric: "requests", GroupBy: "model", Limit: 5}).Validate(); err == nil {
		t.Fatal("breakdown accepted a window of two thousand years")
	}
	if err := (&MetricsTimeSeriesQuery{StartTime: year, EndTime: end, Metric: "request_count", Granularity: "minute"}).Validate(); err != nil {
		t.Fatalf("a one year window should be accepted: %v", err)
	}
	// Whatever granularity is asked for, the largest accepted window still
	// fits the bucket cap once coarsened.
	step := resolveBucketStep("minute", maxMetricsWindow)
	if n := len(step.bucketStarts(end.Add(-maxMetricsWindow), end)); n > maxBuckets {
		t.Fatalf("largest window yields %d buckets at %s, above the cap of %d", n, step.Name, maxBuckets)
	}
}

func TestValidateMetricsTable(t *testing.T) {
	ok := [][]string{{"request_count", "total_cost", "llm_p95_latency_ms", "ttft_p95"}}
	for _, m := range ok {
		if err := validateMetricsTable("model", m, ""); err != nil {
			t.Fatalf("%v rejected: %v", m, err)
		}
	}
	bad := map[string]struct {
		group   string
		metrics []string
		sort    string
	}{
		"no dimension":          {"", []string{"request_count"}, ""},
		"no metrics":            {"model", nil, ""},
		"alias":                 {"model", []string{"requests"}, ""},
		"duplicate":             {"model", []string{"request_count", "request_count"}, ""},
		"wrong level":           {"kind", []string{"llm_call_count"}, ""},
		"sort not in metrics":   {"model", []string{"request_count"}, "total_cost"},
		"eleven metrics":        {"model", []string{"request_count", "error_count", "error_rate", "avg_latency_ms", "p50_latency_ms", "p95_latency_ms", "p99_latency_ms", "total_cost", "cost_per_request", "total_tokens", "input_tokens"}, ""},
		"unknown dimension sql": {"SpanAttributes['x']", []string{"request_count"}, ""},
	}
	for name, c := range bad {
		if err := validateMetricsTable(c.group, c.metrics, c.sort); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}
