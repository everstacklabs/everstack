package modelmetrics

import (
	"strings"
	"testing"
	"time"
)

func TestBuildReportSQLUsesSafeDimensionAndMonthlyBucket(t *testing.T) {
	t.Parallel()

	query := Query{
		Kind:      KindModel,
		Key:       "qwen/qwen3.7-plus",
		Window:    Window6Months,
		Interval:  IntervalMonth,
		StartTime: time.Date(2026, time.January, 28, 0, 0, 0, 0, time.UTC),
		EndTime:   time.Date(2026, time.July, 28, 0, 0, 0, 0, time.UTC),
	}
	sql, args, err := buildReportSQL(query)
	if err != nil {
		t.Fatalf("buildReportSQL() error = %v", err)
	}
	for _, expected := range []string{
		"FROM model_metrics_hourly",
		"toStartOfMonth(period)",
		"canonical_model_id = ?",
		"uniqExact(tenant_id)",
	} {
		if !strings.Contains(sql, expected) {
			t.Fatalf("SQL does not contain %q:\n%s", expected, sql)
		}
	}
	if strings.Contains(sql, query.Key) {
		t.Fatalf("SQL interpolated the user key instead of binding it:\n%s", sql)
	}
	if got, want := len(args), 3; got != want {
		t.Fatalf("len(args) = %d, want %d (%#v)", got, want, args)
	}
	if args[2] != query.Key {
		t.Fatalf("key arg = %#v, want %q", args[2], query.Key)
	}
}

func TestBuildReportSQLAllTimeOmitsLowerBound(t *testing.T) {
	t.Parallel()

	sql, args, err := buildReportSQL(Query{
		Kind:     KindProvider,
		Key:      "openai",
		Window:   WindowAll,
		Interval: IntervalDay,
		EndTime:  time.Date(2026, time.July, 28, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("buildReportSQL() error = %v", err)
	}
	if strings.Contains(sql, "period >= ?") {
		t.Fatalf("all-time SQL unexpectedly has a lower bound:\n%s", sql)
	}
	if got, want := len(args), 2; got != want {
		t.Fatalf("len(args) = %d, want %d (%#v)", got, want, args)
	}
}
