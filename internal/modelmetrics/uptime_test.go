package modelmetrics

import (
	"strings"
	"testing"
	"time"
)

func TestDerivePublicMetricsJudgesOnlyProviderFailures(t *testing.T) {
	t.Parallel()
	// 10 calls: 6 served, 1 provider 503, 2 bad keys, 1 undecodable body.
	got := derivePublicMetrics(Metrics{
		Requests: 10, Errors: 4, ProviderErrors: 1, CallerErrors: 2,
	})
	if got.Successes != 6 || got.ProviderErrors != 1 || got.CallerErrors != 2 || got.UnclassifiedErrors != 1 {
		t.Fatalf("split = %+v", got)
	}
	if got.Uptime == nil || *got.Uptime != 6.0/7.0 {
		t.Fatalf("uptime = %v, want 6/7", got.Uptime)
	}
	if got.SuccessRate != 0.6 {
		t.Fatalf("success rate = %v, want 0.6 (unchanged meaning)", got.SuccessRate)
	}
}

func TestDerivePublicMetricsHasNoUptimeWhenNothingWasJudged(t *testing.T) {
	t.Parallel()
	// Every call was the caller's fault: the provider was never tested.
	got := derivePublicMetrics(Metrics{Requests: 3, Errors: 3, CallerErrors: 3})
	if got.Uptime != nil {
		t.Fatalf("uptime = %v, want none", *got.Uptime)
	}
	if got := derivePublicMetrics(Metrics{}); got.Uptime != nil {
		t.Fatalf("empty bucket uptime = %v, want none", *got.Uptime)
	}
}

func TestDerivePublicMetricsReportsAnOutage(t *testing.T) {
	t.Parallel()
	got := derivePublicMetrics(Metrics{Requests: 4, Errors: 4, ProviderErrors: 4})
	if got.Uptime == nil || *got.Uptime != 0 {
		t.Fatalf("uptime = %v, want 0", got.Uptime)
	}
}

func TestReportSQLReadsTheOfficialEndpointTable(t *testing.T) {
	t.Parallel()
	sql, _, err := buildReportSQL(Query{
		Kind: KindProvider, Key: "openai", Window: WindowAll, Interval: IntervalDay,
		EndTime: time.Date(2026, time.December, 4, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"FROM model_metrics_hourly_v2", "sum(provider_error_count)", "sum(caller_error_count)", "endpoint = 'official'"} {
		if !strings.Contains(sql, want) {
			t.Fatalf("report SQL lacks %q:\n%s", want, sql)
		}
	}
}

func TestBreakdownSQLReadsOfficialEndpointsOnly(t *testing.T) {
	t.Parallel()
	sql, _, err := buildBreakdownSQL(BreakdownQuery{
		Provider: "openai", Interval: IntervalDay,
		EndTime: time.Date(2026, time.December, 4, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, "endpoint = 'official'") || !strings.Contains(sql, "FROM model_metrics_hourly_v2") {
		t.Fatalf("breakdown SQL reads more than official endpoints:\n%s", sql)
	}
}
