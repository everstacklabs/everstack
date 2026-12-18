package eval_runner

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEvalHistorySeparatesAnswerFromJudgesAndPreservesFailure(t *testing.T) {
	clearGatewayOverrides(t)
	h := newLeaseHarness(t)
	db := h.openDB(t)
	defer db.Close()
	ctx := t.Context()
	run := h.insertRun(ctx, t, db, "running", 1)
	run.Scorers = []ScoreConfig{{Name: "quality", EvalPrompt: "Grade the response", EvalModel: "judge", ScorerType: "llm_judge", OutputType: "numeric"}}
	r := newLeaseTestRunner(db, "tester")
	require.NoError(t, r.ensureRunItems(ctx, run))
	items, err := r.listPendingItems(ctx, run)
	require.NoError(t, err)
	require.Len(t, items, 1)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var input struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		price, content := ".007", "Answer"
		if input.Model == "judge" {
			price, content = ".013", "invalid judge output"
		}
		w.Header().Set("Grpc-Metadata-X-Evs-Eval-Cost-Usd", price)
		fmt.Fprintf(w, `{"model":"%s","choices":[{"message":{"content":"%s"}}],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}}`, input.Model, content)
	}))
	defer gateway.Close()
	t.Setenv("EVS_EVAL_RUNNER_GATEWAY_URL", gateway.URL)
	require.NoError(t, r.processItem(ctx, run, items[0], 0))
	var status string
	var cost float64
	var data []byte
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status, cost, token_usage FROM eval_run_items WHERE id=$1", items[0].ID).Scan(&status, &cost, &data))
	require.Equal(t, "failed", status)
	require.Equal(t, .007, cost)
	var usage struct {
		Total  int `json:"total_tokens"`
		Answer struct {
			USD *float64 `json:"estimatedUsd"`
		} `json:"answer_inference"`
		Grading struct {
			USD *float64 `json:"estimatedUsd"`
		} `json:"grading_inference"`
	}
	require.NoError(t, json.Unmarshal(data, &usage))
	require.Equal(t, 120, usage.Total)
	require.NotNil(t, usage.Answer.USD)
	require.Equal(t, .007, *usage.Answer.USD)
	require.NotNil(t, usage.Grading.USD)
	require.Equal(t, .013, *usage.Grading.USD)
}

func TestEvalComparisonOnlyIncludesZerosWithEvidence(t *testing.T) {
	h := newLeaseHarness(t)
	db := h.openDB(t)
	defer db.Close()
	ctx := t.Context()
	run := h.insertRun(ctx, t, db, "running", 1)
	r := newLeaseTestRunner(db, "tester")
	require.NoError(t, r.ensureRunItems(ctx, run))
	for _, tc := range []struct {
		data  string
		cost  float64
		known bool
	}{
		{`{}`, 0, false},
		{`{"answer_inference":{"unpricedCalls":1,"knownSubtotalUsd":0.04}}`, 0, false},
		{`{"answer_inference":{"estimatedUsd":0}}`, 0, true},
		{`{}`, .01, true},
	} {
		_, err := db.ExecContext(ctx, "UPDATE eval_run_items SET token_usage=$2,cost=$3 WHERE eval_run_id=$1", run.ID, tc.data, tc.cost)
		require.NoError(t, err)
		items, err := loadComparisonItems(ctx, db, run.TenantID, run.ID)
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, tc.known, items[0].Cost.Valid, tc.data)
	}
}
