package eval_runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"

	"github.com/jmoiron/sqlx"
)

// ScoreRegression captures a single score that regressed relative to the baseline.
type ScoreRegression struct {
	ScorerID     string  `json:"scorer_id,omitempty"`
	Worse        int     `json:"worse"`
	Better       int     `json:"better"`
	Pairs        int     `json:"pairs"`
	Verdict      string  `json:"verdict"`
	ScoreName    string  `json:"score_name"`
	BaselineAvg  float64 `json:"baseline_avg"`
	CurrentAvg   float64 `json:"current_avg"`
	Delta        float64 `json:"delta"`         // current - baseline (negative = worse)
	DeltaPercent float64 `json:"delta_percent"` // relative change as fraction
	Regressed    bool    `json:"regressed"`
}

// RegressionResult is the full comparison between the current run and its baseline.
type RegressionResult struct {
	Grade         ComparisonGrade   `json:"grade"`
	Rationale     string            `json:"rationale"`
	BaselineRunID string            `json:"baseline_run_id"`
	HasRegression bool              `json:"has_regression"`
	Scores        []ScoreRegression `json:"scores"`
}

// Regression alerts and CI use the very same pairs, significance tests,
// coverage guard and cost/latency verdict as the interactive comparison.
func CheckRegression(ctx context.Context, db *sqlx.DB, tenantID, runID string) (*RegressionResult, error) {
	var baseline string
	err := db.GetContext(ctx, &baseline, `
        SELECT b.id FROM eval_runs r JOIN eval_runs b ON b.tenant_id=r.tenant_id
            AND b.dataset_id=r.dataset_id AND b.id<>r.id AND b.status='completed'
            AND CASE WHEN r.run_trigger='ci' AND r.schedule_id IS NOT NULL THEN b.id=r.baseline_run_id
                     ELSE b.is_baseline END
            AND b.schedule_id IS NOT DISTINCT FROM r.schedule_id
            AND (r.schedule_id IS NOT NULL OR (b.eval_target_type=r.eval_target_type AND b.eval_target_id=r.eval_target_id))
        WHERE r.id=$1 AND r.tenant_id=$2 AND r.status='completed' AND r.run_trigger<>'playground'
        ORDER BY b.updated_at DESC,b.id LIMIT 1`, runID, tenantID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cmp, err := ComputeComparison(ctx, db, tenantID, baseline, runID, false)
	if err != nil {
		return nil, err
	}
	return regressionFromComparison(baseline, cmp), nil
}

func regressionFromComparison(baseline string, cmp *ComparisonResult) *RegressionResult {
	result := &RegressionResult{BaselineRunID: baseline, Grade: cmp.Overall, Rationale: cmp.Rationale, HasRegression: cmp.Overall == GradeRegression}
	for _, m := range cmp.ScorerResults {
		var percent float64
		if m.BaselineMean != 0 {
			percent = m.MeanDiff / math.Abs(m.BaselineMean)
		}
		result.Scores = append(result.Scores, ScoreRegression{ScorerID: m.ScorerID, Worse: m.Worse, Better: m.Better, Pairs: m.N, Verdict: m.Verdict, ScoreName: m.Name, BaselineAvg: m.BaselineMean, CurrentAvg: m.CandidateMean, Delta: m.MeanDiff, DeltaPercent: percent, Regressed: m.Verdict == verdictRegression})
	}
	return result
}

// Persist only for the completed attempt that produced the comparison.
func StoreRegressionResult(ctx context.Context, db *sqlx.DB, tenantID, runID string, epoch int64, result *RegressionResult) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, `UPDATE eval_runs SET regression_result=$2,baseline_run_id=$3,updated_at=NOW()
        WHERE id=$1 AND tenant_id=$4 AND status='completed' AND lease_epoch=$5`, runID, raw, result.BaselineRunID, tenantID, epoch)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errEvalRunLeaseLost
	}
	return err
}

// Serialize competing baseline promotions on the tenant's dataset. Saved
// evaluations can compare two models. Unfiled runs keep legacy target scope.
func SetBaseline(ctx context.Context, db *sqlx.DB, tenantID, runID string) error {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var datasetID string
	err = tx.GetContext(ctx, &datasetID, `SELECT d.id FROM datasets d JOIN eval_runs r ON r.dataset_id=d.id AND r.tenant_id=d.tenant_id
        WHERE r.id=$1 AND r.tenant_id=$2 FOR UPDATE OF d`, runID, tenantID)
	if err != nil {
		return err
	}
	var state string
	if err := tx.GetContext(ctx, &state, `SELECT CASE WHEN run_trigger='playground' THEN 'playground' ELSE status END FROM eval_runs WHERE id=$1 AND tenant_id=$2 FOR UPDATE`, runID, tenantID); err != nil {
		return err
	}
	if state == "playground" {
		return invalidEvaluation("save an evaluation and run the full dataset before choosing a baseline")
	}
	if state != "completed" {
		return fmt.Errorf("%w: only completed runs can be baselines", ErrInvalidEvaluation)
	}
	res, err := tx.ExecContext(ctx, `UPDATE eval_runs b SET is_baseline=(b.id=$1),updated_at=NOW()
        FROM eval_runs r WHERE r.id=$1 AND r.tenant_id=$2 AND b.tenant_id=$2 AND b.dataset_id=$3 AND (b.is_baseline OR b.id=$1)
        AND b.schedule_id IS NOT DISTINCT FROM r.schedule_id
        AND (r.schedule_id IS NOT NULL OR (b.eval_target_type=r.eval_target_type AND b.eval_target_id=r.eval_target_id))`,
		runID, tenantID, datasetID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n < 1 {
		return fmt.Errorf("could not set baseline")
	}
	return tx.Commit()
}
