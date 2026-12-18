package everstack

import (
	"context"
	"fmt"
	"net/url"
)

// EvaluationsResource provides evaluation operations.
type EvaluationsResource struct {
	Runs          *EvalRunsResource
	Schedules     *EvalSchedulesResource
	SamplingRules *EvalSamplingRulesResource

	t *Transport
}

func newEvaluationsResource(t *Transport) *EvaluationsResource {
	return &EvaluationsResource{
		Runs:          &EvalRunsResource{t: t},
		Schedules:     &EvalSchedulesResource{t: t},
		SamplingRules: &EvalSamplingRulesResource{t: t},
		t:             t,
	}
}

// Save saves a versioned evaluation with its dataset, target, scorers and gates.
func (r *EvaluationsResource) Save(ctx context.Context, evaluation map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluations", map[string]any{"evaluation": evaluation}, nil, &out)
	return out, err
}

// Get fetches an evaluation and its recent runs.
func (r *EvaluationsResource) Get(ctx context.Context, evaluationID string) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "GET", "/v1/evaluations/"+url.PathEscape(evaluationID), nil, nil, &out)
	return out, err
}

// List lists saved evaluations.
func (r *EvaluationsResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var out map[string]any
	err := r.t.Request(ctx, "GET", "/v1/evaluations", nil, q, &out)
	return out, err
}

// Delete removes a saved definition while keeping run history.
func (r *EvaluationsResource) Delete(ctx context.Context, evaluationID string) error {
	return r.t.Request(ctx, "DELETE", "/v1/evaluations/"+url.PathEscape(evaluationID), nil, nil, nil)
}

// StartCheck launches a saved CI check with its pinned baseline and pass criteria.
func (r *EvaluationsResource) StartCheck(ctx context.Context, evaluationID string, name string) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluations/"+url.PathEscape(evaluationID)+"/checks", map[string]any{"name": name}, nil, &out)
	return out, err
}

// GetCheck reads an aggregate CI result without prompts, individual answers or traces.
func (r *EvaluationsResource) GetCheck(ctx context.Context, evaluationID string, runID string) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "GET", "/v1/evaluations/"+url.PathEscape(evaluationID)+"/checks/"+url.PathEscape(runID), nil, nil, &out)
	return out, err
}

// ComparisonRows pages through matched answers for a persisted comparison.
func (r *EvaluationsResource) ComparisonRows(ctx context.Context, comparisonID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var out map[string]any
	err := r.t.Request(ctx, "GET", "/v1/comparisons/"+url.PathEscape(comparisonID)+"/rows", nil, q, &out)
	return out, err
}

// PlaygroundPage previews an example selection or inspect a draft run.
func (r *EvaluationsResource) PlaygroundPage(ctx context.Context, body map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluations/playground/rows", body, nil, &out)
	return out, err
}

// DatasetQuality reads dataset evidence for the quality view.
func (r *EvaluationsResource) DatasetQuality(ctx context.Context, body map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluations/quality/datasets", body, nil, &out)
	return out, err
}

// TrafficQuality reads traffic evidence for the quality view.
func (r *EvaluationsResource) TrafficQuality(ctx context.Context, body map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluations/quality/traffic", body, nil, &out)
	return out, err
}

// ReviewQuality reads review evidence for the quality view.
func (r *EvaluationsResource) ReviewQuality(ctx context.Context, body map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluations/quality/reviews", body, nil, &out)
	return out, err
}

// RunScores lists run scores for a measure.
func (r *EvaluationsResource) RunScores(ctx context.Context, body map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluation-scores/runs", body, nil, &out)
	return out, err
}

// TrafficScores lists traffic scores for a measure.
func (r *EvaluationsResource) TrafficScores(ctx context.Context, body map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluation-scores/traffic", body, nil, &out)
	return out, err
}

// ReviewScores lists review scores for a measure.
func (r *EvaluationsResource) ReviewScores(ctx context.Context, body map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/evaluation-scores/reviews", body, nil, &out)
	return out, err
}

// Score scores an answer against saved scorers or test a draft scorer.
func (r *EvaluationsResource) Score(ctx context.Context, body map[string]any) (map[string]any, error) {
	var out map[string]any
	err := r.t.Request(ctx, "POST", "/v1/score-output", body, nil, &out)
	return out, err
}

// GenerateScorer generates a scorer definition from a natural-language intent.
func (r *EvaluationsResource) GenerateScorer(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/scorers/generate", body, nil, &resp)
}

// EvalSamplingRulesResource provides sampling evaluation rule operations.
type EvalSamplingRulesResource struct {
	t *Transport
}

// Create creates a sampling evaluation rule.
func (r *EvalSamplingRulesResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	return r.ruleRequest(ctx, "POST", "/v1/sampling-eval-rules", body)
}

// Get retrieves a sampling evaluation rule by ID.
func (r *EvalSamplingRulesResource) Get(ctx context.Context, ruleID string) (map[string]any, error) {
	return r.ruleRequest(ctx, "GET", fmt.Sprintf("/v1/sampling-eval-rules/%s", url.PathEscape(ruleID)), nil)
}

// Update updates a sampling evaluation rule.
func (r *EvalSamplingRulesResource) Update(ctx context.Context, ruleID string, body map[string]any) (map[string]any, error) {
	return r.ruleRequest(ctx, "PATCH", fmt.Sprintf("/v1/sampling-eval-rules/%s", url.PathEscape(ruleID)), body)
}

// Delete deletes a sampling evaluation rule.
func (r *EvalSamplingRulesResource) Delete(ctx context.Context, ruleID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/sampling-eval-rules/%s", url.PathEscape(ruleID)), nil, nil, nil)
}

// List lists sampling evaluation rules.
func (r *EvalSamplingRulesResource) List(ctx context.Context, body map[string]any) (map[string]any, error) {
	if body == nil {
		body = map[string]any{}
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/sampling-eval-rules/list", body, nil, &resp)
}

// RunNow runs a sampling evaluation rule immediately.
func (r *EvalSamplingRulesResource) RunNow(ctx context.Context, ruleID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/sampling-eval-rules/%s/run", url.PathEscape(ruleID)), map[string]any{}, nil, &resp)
}

func (r *EvalSamplingRulesResource) ruleRequest(ctx context.Context, method, path string, body map[string]any) (map[string]any, error) {
	var requestBody any = body
	if body == nil {
		requestBody = nil
	}
	var resp map[string]any
	if err := r.t.Request(ctx, method, path, requestBody, nil, &resp); err != nil {
		return nil, err
	}
	rule, ok := resp["rule"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("everstack: response missing rule object")
	}
	return rule, nil
}

// --- Runs ---

// EvalRunsResource provides eval run operations.
type EvalRunsResource struct {
	t *Transport
}

// Create creates an eval run.
func (r *EvalRunsResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/eval-runs", body, nil, &resp)
}

// Get retrieves an eval run by ID.
func (r *EvalRunsResource) Get(ctx context.Context, runID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/eval-runs/%s", runID), nil, nil, &resp)
}

// List lists eval runs.
func (r *EvalRunsResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/eval-runs", nil, q, &resp)
}

// Cancel cancels a running eval.
func (r *EvalRunsResource) Cancel(ctx context.Context, runID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/eval-runs/%s/cancel", runID), map[string]any{}, nil, &resp)
}

// Delete deletes an eval run.
func (r *EvalRunsResource) Delete(ctx context.Context, runID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/eval-runs/%s", runID), nil, nil, nil)
}

// Retry retries a failed eval run.
func (r *EvalRunsResource) Retry(ctx context.Context, runID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/eval-runs/%s/retry", runID), map[string]any{}, nil, &resp)
}

// GetItems retrieves items for an eval run.
func (r *EvalRunsResource) GetItems(ctx context.Context, evalRunID string, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/eval-runs/%s/items", evalRunID), nil, q, &resp)
}

// GetSummary retrieves the summary for an eval run.
func (r *EvalRunsResource) GetSummary(ctx context.Context, runID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/eval-runs/%s/summary", runID), nil, nil, &resp)
}

// Compare compares two eval runs.
func (r *EvalRunsResource) Compare(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/eval-runs/compare", body, nil, &resp)
}

// SetBaseline sets a baseline for an eval run.
func (r *EvalRunsResource) SetBaseline(ctx context.Context, evalRunID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", fmt.Sprintf("/v1/eval-runs/%s/baseline", evalRunID), body, nil, &resp)
}

// --- Schedules ---

// EvalSchedulesResource provides eval schedule operations.
type EvalSchedulesResource struct {
	t *Transport
}

// Create creates an eval schedule.
func (r *EvalSchedulesResource) Create(ctx context.Context, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "POST", "/v1/eval-schedules", body, nil, &resp)
}

// Get retrieves an eval schedule by ID.
func (r *EvalSchedulesResource) Get(ctx context.Context, scheduleID string) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", fmt.Sprintf("/v1/eval-schedules/%s", scheduleID), nil, nil, &resp)
}

// List lists eval schedules.
func (r *EvalSchedulesResource) List(ctx context.Context, params ...url.Values) (map[string]any, error) {
	var q url.Values
	if len(params) > 0 {
		q = params[0]
	}
	var resp map[string]any
	return resp, r.t.Request(ctx, "GET", "/v1/eval-schedules", nil, q, &resp)
}

// Update updates an eval schedule.
func (r *EvalSchedulesResource) Update(ctx context.Context, scheduleID string, body map[string]any) (map[string]any, error) {
	var resp map[string]any
	return resp, r.t.Request(ctx, "PATCH", fmt.Sprintf("/v1/eval-schedules/%s", scheduleID), body, nil, &resp)
}

// Delete deletes an eval schedule.
func (r *EvalSchedulesResource) Delete(ctx context.Context, scheduleID string) error {
	return r.t.Request(ctx, "DELETE", fmt.Sprintf("/v1/eval-schedules/%s", scheduleID), nil, nil, nil)
}
