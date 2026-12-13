package eval_runner

import "testing"

func TestRegressionUsesPairedVerdictEvenWhenMeansDiffer(t *testing.T) {
	cmp := &ComparisonResult{Overall: GradeInsufficientData, ScorerResults: []ScorerResult{{Name: "accuracy", BaselineMean: 1, CandidateMean: 0.5, MeanDiff: -0.5, Verdict: verdictInsufficient}}}
	if r := regressionFromComparison("base", cmp); r.HasRegression || r.Scores[0].Regressed {
		t.Fatal("a small sample must not trigger the old 5% gate")
	}
	cmp.Overall = GradeRegression
	cmp.ScorerResults[0].Verdict = verdictRegression
	if r := regressionFromComparison("base", cmp); !r.HasRegression || !r.Scores[0].Regressed || r.BaselineRunID != "base" {
		t.Fatalf("lost regression: %+v", r)
	}
	cmp.Overall = GradeTradeoff
	if r := regressionFromComparison("base", cmp); r.HasRegression || !r.Scores[0].Regressed {
		t.Fatal("per-score changes must not override overall tradeoff")
	}
}

func TestGatesRequireCompleteScores(t *testing.T) {
	gates := []byte(`[{"minimum":0.8,"scorer_name":"Recall","scorer_config_id":"s"}]`)
	summary := []byte(`{"scores":[{"name":"Recall","avgScore":0.8,"count":2}]}`)
	for _, tc := range []struct {
		status string
		total  int32
		pass   bool
	}{{"completed", 2, true}, {"completed", 3, false}, {"failed", 2, false}, {"running", 2, false}, {"completed", 0, false}} {
		results := GateResults(gates, summary, tc.total, tc.status)
		if len(results) != 1 || results[0].Passed != tc.pass || (results[0].Actual != nil) != tc.pass {
			t.Fatalf("%+v: %+v", tc, results)
		}
	}
	if GateResults(gates, []byte("{}"), 1, "completed")[0].Passed {
		t.Fatal("missing score passed")
	}
	partial := []byte(`{"scores":[{"name":"Recall","avgScore":0.8,"count":2},{"name":"Other","count":"missing"}]}`)
	if result := GateResults(gates, partial, 2, "completed")[0]; result.Passed || result.Actual != nil {
		t.Fatal("a partially decoded summary passed")
	}
}
