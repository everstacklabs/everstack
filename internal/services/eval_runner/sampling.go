package eval_runner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	traces "github.com/everstacklabs/everstack/internal/query/handlers/traces"
)

// SamplingEvalRuleRecord is an independently configurable live trigger.
// A linked evaluation supplies defaults, never a reference answer.
type SamplingEvalRuleRecord struct {
	ID                   string         `db:"id" json:"id"`
	TenantID             string         `db:"tenant_id" json:"tenant_id"`
	Name                 string         `db:"name" json:"name"`
	Description          string         `db:"description" json:"description"`
	FilterPredicate      []byte         `db:"filter_predicate" json:"filter_predicate"`
	SampleRate           float64        `db:"sample_rate" json:"sample_rate"`
	ScorerConfigIDs      pq.StringArray `db:"scorer_config_ids" json:"scorer_config_ids"`
	LookbackSeconds      int            `db:"lookback_seconds" json:"lookback_seconds"`
	IntervalSeconds      int            `db:"interval_seconds" json:"interval_seconds"`
	Enabled              bool           `db:"enabled" json:"enabled"`
	LastRunAt            sql.NullTime   `db:"last_run_at" json:"last_run_at"`
	LastRunTraceCount    int            `db:"last_run_trace_count" json:"last_run_trace_count"`
	LastRunError         string         `db:"last_run_error" json:"last_run_error"`
	LastProcessedTraceAt sql.NullTime   `db:"last_processed_trace_at" json:"last_processed_trace_at"`
	EvaluationID         sql.NullString `db:"evaluation_id"`
	Revision             int32          `db:"revision"`
	LastRunMatched       int            `db:"last_run_matched"`
	LastRunScores        int            `db:"last_run_scores"`
	LastProcessedTraceID string         `db:"last_processed_trace_id"`
	ClaimUntil           sql.NullTime   `db:"claim_until"`
	CreatedAt            time.Time      `db:"created_at" json:"created_at"`
	UpdatedAt            time.Time      `db:"updated_at" json:"updated_at"`
}

// samplingEvalRuleColumns feeds SamplingEvalRuleRecord from `sampling_eval_rules`.
const samplingEvalRuleColumns = `id, tenant_id, name, description, filter_predicate, sample_rate,
	scorer_config_ids, lookback_seconds, interval_seconds, enabled, last_run_at,
	last_run_trace_count, last_run_error, last_processed_trace_at, created_at, updated_at,
    evaluation_id, revision, last_run_matched, last_run_scores, last_processed_trace_id, claim_until`

var ErrSamplingBusy = errors.New("this live evaluation is running. Try again when the current sample finishes")

func (rec *SamplingEvalRuleRecord) validate(ctx context.Context, db *sqlx.DB) ([]ScoreConfig, error) {
	rec.Name = strings.TrimSpace(rec.Name)
	if rec.TenantID == "" || rec.Name == "" || len([]rune(rec.Name)) > 512 {
		return nil, invalidEvaluation("provide a live evaluation name of up to 512 characters")
	}
	if math.IsNaN(rec.SampleRate) || rec.SampleRate < 0 || rec.SampleRate > 1 {
		return nil, invalidEvaluation("sample rate must be between 0 and 1")
	}
	if rec.LookbackSeconds < 1 || rec.IntervalSeconds < 0 {
		return nil, invalidEvaluation("provide a positive lookback and a nonnegative interval")
	}
	if len(rec.FilterPredicate) == 0 {
		rec.FilterPredicate = []byte("{}")
	}
	if _, err := traces.ParseTrafficFilter(rec.FilterPredicate); err != nil {
		return nil, invalidEvaluation(err.Error())
	}
	if rec.EvaluationID.Valid {
		var found bool
		if err := db.GetContext(ctx, &found, `SELECT EXISTS(SELECT 1 FROM eval_schedules WHERE tenant_id=$1 AND id=$2)`, rec.TenantID, rec.EvaluationID.String); err != nil {
			return nil, err
		}
		if !found {
			return nil, invalidEvaluation("linked evaluation is unavailable")
		}
	}
	if len(rec.ScorerConfigIDs) == 0 {
		return nil, invalidEvaluation("select at least one automatic scorer")
	}
	configs, err := (&Runner{db: db}).loadScoreConfigs(ctx, rec.TenantID, rec.ScorerConfigIDs)
	if err != nil {
		return nil, err
	}
	if len(configs) != len(rec.ScorerConfigIDs) {
		return nil, invalidEvaluation("each selected scorer must be active and unique")
	}
	for _, c := range configs {
		if err := ValidateAutomatedScorer(c); err != nil {
			return nil, invalidEvaluation(err.Error())
		}
		switch strings.ToLower(c.DataType) {
		case "builtin_exact_match", "builtin_levenshtein", "builtin_tool_correctness", "builtin_tool_correctness_ordered":
			return nil, invalidEvaluation(fmt.Sprintf("%q needs a reference answer. Use this scorer on a dataset", c.Name))
		}
	}
	return configs, nil
}

func SaveSamplingEvalRule(ctx context.Context, db *sqlx.DB, rec *SamplingEvalRuleRecord) error {
	if _, err := rec.validate(ctx, db); err != nil {
		return err
	}
	create := rec.ID == ""
	if create {
		rec.ID = uuid.NewString()
	}
	args := []any{rec.ID, rec.TenantID, rec.Name, rec.Description, rec.FilterPredicate, rec.SampleRate, rec.ScorerConfigIDs,
		rec.LookbackSeconds, rec.IntervalSeconds, rec.Enabled, rec.EvaluationID}
	query := `INSERT INTO sampling_eval_rules (id,tenant_id,name,description,filter_predicate,sample_rate,scorer_config_ids,
        lookback_seconds,interval_seconds,enabled,evaluation_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`
	if !create {
		args = append(args, rec.Revision)
		query = `UPDATE sampling_eval_rules SET name=$3,description=$4,filter_predicate=$5,sample_rate=$6,scorer_config_ids=$7,
            lookback_seconds=$8,interval_seconds=$9,enabled=$10,evaluation_id=$11,revision=revision+1
            WHERE id=$1 AND tenant_id=$2 AND revision=$12 AND (claim_until IS NULL OR claim_until<now())`
	}
	err := db.GetContext(ctx, rec, query+" RETURNING "+samplingEvalRuleColumns, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return samplingWriteConflict(ctx, db, rec.ID, rec.TenantID)
	}
	return err
}

// PauseSamplingEvalRule also works for legacy rules with stale references.
func PauseSamplingEvalRule(ctx context.Context, db *sqlx.DB, rec *SamplingEvalRuleRecord) error {
	err := db.GetContext(ctx, rec, `UPDATE sampling_eval_rules SET enabled=FALSE,revision=revision+1
        WHERE id=$1 AND tenant_id=$2 AND revision=$3 RETURNING `+samplingEvalRuleColumns, rec.ID, rec.TenantID, rec.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrEvaluationChanged
	}
	return err
}

func GetSamplingEvalRule(ctx context.Context, db *sqlx.DB, id, tenantID string) (*SamplingEvalRuleRecord, error) {
	var rec SamplingEvalRuleRecord
	err := db.GetContext(ctx, &rec, `SELECT `+samplingEvalRuleColumns+` FROM sampling_eval_rules WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func samplingWriteConflict(ctx context.Context, db *sqlx.DB, id, tenant string) error {
	rec, err := GetSamplingEvalRule(ctx, db, id, tenant)
	if err != nil {
		return err
	}
	if rec.ClaimUntil.Valid && rec.ClaimUntil.Time.After(time.Now()) {
		return ErrSamplingBusy
	}
	return ErrEvaluationChanged
}

func ListSamplingEvalRules(ctx context.Context, db *sqlx.DB, tenantID, evaluationID string, enabledOnly bool, limit, offset int) ([]SamplingEvalRuleRecord, int, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		return nil, 0, invalidEvaluation("offset cannot be negative")
	}
	const filter = ` FROM sampling_eval_rules WHERE tenant_id=$1 AND ($2::text='' OR evaluation_id=$2) AND (NOT $3::boolean OR enabled)`
	var rules []SamplingEvalRuleRecord
	if err := db.SelectContext(ctx, &rules, `SELECT `+samplingEvalRuleColumns+filter+` ORDER BY created_at DESC,id LIMIT $4 OFFSET $5`,
		tenantID, evaluationID, enabledOnly, limit, offset); err != nil {
		return nil, 0, err
	}
	var total int
	err := db.GetContext(ctx, &total, "SELECT count(*)"+filter, tenantID, evaluationID, enabledOnly)
	return rules, total, err
}

func DeleteSamplingEvalRule(ctx context.Context, db *sqlx.DB, id, tenantID string) error {
	result, err := db.ExecContext(ctx, `DELETE FROM sampling_eval_rules WHERE id=$1 AND tenant_id=$2 AND (claim_until IS NULL OR claim_until<now())`, id, tenantID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		err := samplingWriteConflict(ctx, db, id, tenantID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	return nil
}
