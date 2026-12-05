package alerts

import (
	"context"
	"errors"
	"testing"
)

func TestPickableBuiltinRulesLeaveOutIssueRules(t *testing.T) {
	pickable := PickableBuiltinRules()
	if len(pickable) != len(AllBuiltinRules())-len(IssueBuiltinRules()) {
		t.Fatalf("pickable=%d, want every built-in but the issue rules", len(pickable))
	}
	for _, b := range pickable {
		if b.Category == "issues" {
			t.Fatalf("%s is an issue rule; every tenant already has those", b.Key)
		}
	}
}

func TestSeedSelectedBuiltinRules(t *testing.T) {
	managedAlerts(t, false)
	ctx := context.Background()

	t.Run("seeds only the picked keys", func(t *testing.T) {
		store := &policyStore{}
		n, err := SeedSelectedBuiltinRules(ctx, store, "t1", []string{"high_error_rate", "agent_looping", "high_error_rate"})
		if err != nil || n != 2 {
			t.Fatalf("seeded=%d err=%v, want 2", n, err)
		}
		got := map[string]bool{}
		for _, r := range store.rules {
			got[r.BuiltinKey.String] = true
		}
		if len(got) != 2 || !got["high_error_rate"] || !got["agent_looping"] {
			t.Fatalf("seeded %v", got)
		}
	})

	t.Run("skips rules the tenant already has", func(t *testing.T) {
		store := &policyStore{}
		if _, err := SeedSelectedBuiltinRules(ctx, store, "t1", []string{"high_latency"}); err != nil {
			t.Fatal(err)
		}
		n, err := SeedSelectedBuiltinRules(ctx, store, "t1", []string{"high_latency", "high_cost"})
		if err != nil || n != 1 {
			t.Fatalf("seeded=%d err=%v, want 1", n, err)
		}
	})

	t.Run("no keys seeds everything", func(t *testing.T) {
		store := &policyStore{}
		n, err := SeedSelectedBuiltinRules(ctx, store, "t1", nil)
		if err != nil || int(n) != len(AllBuiltinRules()) {
			t.Fatalf("seeded=%d err=%v", n, err)
		}
	})

	t.Run("an unknown key writes nothing", func(t *testing.T) {
		store := &policyStore{}
		_, err := SeedSelectedBuiltinRules(ctx, store, "t1", []string{"high_error_rate", "nope"})
		var unknown *UnknownBuiltinKeyError
		if !errors.As(err, &unknown) || unknown.Key != "nope" {
			t.Fatalf("err=%v, want UnknownBuiltinKeyError for nope", err)
		}
		if len(store.rules) != 0 {
			t.Fatalf("wrote %d rules before failing", len(store.rules))
		}
	})
}

func TestEvaluateRuleSkipsEmptyWindow(t *testing.T) {
	// No store: if the evaluator went on to judge the value, it would panic.
	e := &Evaluator{}
	e.query = func(context.Context, *AlertRuleRecord) (float64, error) { return 0, errNoData }
	rule := &AlertRuleRecord{ID: "r", TenantID: "t1", Metric: "score.rate_true.task_completion.finished", Operator: "<", Threshold: 0.7}
	if err := e.evaluateRule(context.Background(), rule); err != nil {
		t.Fatalf("empty window: %v", err)
	}
}
