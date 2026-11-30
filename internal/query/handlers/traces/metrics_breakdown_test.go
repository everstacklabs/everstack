package traces

import (
	"testing"
	"time"
)

func TestMetricsBreakdownQuery_ValidateGroupBy(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	base := func(metric, groupBy string) *MetricsBreakdownQuery {
		return &MetricsBreakdownQuery{
			StartTime: now.Add(-time.Hour),
			EndTime:   now,
			Metric:    metric,
			GroupBy:   groupBy,
			Limit:     5,
		}
	}
	for _, groupBy := range []string{"model", "provider", "environment", "trace_name", "kind", "session", "user", "provider_api_key_id"} {
		if err := base("cost", groupBy).Validate(); err != nil {
			t.Fatalf("group_by %q should be valid for a request metric, got %v", groupBy, err)
		}
	}
	for _, groupBy := range []string{"model", "provider", "error_type", "status_code"} {
		if err := base("llm_error_count", groupBy).Validate(); err != nil {
			t.Fatalf("group_by %q should be valid for an LLM-call metric, got %v", groupBy, err)
		}
	}
	// A dimension belongs to a population: a trace has no single error type,
	// and a generation span has no session.
	if err := base("cost", "error_type").Validate(); err == nil {
		t.Fatal("request metric grouped by error_type should be rejected")
	}
	if err := base("llm_call_count", "session").Validate(); err == nil {
		t.Fatal("LLM-call metric grouped by session should be rejected")
	}
	if err := base("cost", "prompt_version").Validate(); err == nil {
		t.Fatal("group_by prompt_version should be rejected (no prompt-version span attribute yet)")
	}
	if err := base("cost", "").Validate(); err == nil {
		t.Fatal("a breakdown without group_by should be rejected")
	}
	if err := base("made_up", "model").Validate(); err == nil {
		t.Fatal("unknown metric should be rejected")
	}
}
