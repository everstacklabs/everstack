package eval_runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/robfig/cron/v3"
)

// A gate is bound to a scorer by ID. Freeze its name on launch, since
// historical score maps are keyed by the name at execution time.
type Gate struct {
	ScorerConfigID string  `json:"scorer_config_id"`
	Minimum        float64 `json:"minimum"`
	ScorerName     string  `json:"scorer_name,omitempty"`
}

type GateResult struct {
	Gate
	Actual *float64
	Passed bool
}

type scoreStatistic struct {
	Name     string
	AvgScore *float64
	Count    int32
}

func GateResults(raw, summary []byte, total int32, status string) []GateResult {
	var gates []Gate
	if len(raw) == 0 || json.Unmarshal(raw, &gates) != nil {
		return nil
	}
	var stats struct {
		Scores []scoreStatistic
	}
	if err := json.Unmarshal(summary, &stats); err != nil {
		// A partially decoded summary cannot establish that a gate passed.
		stats.Scores = nil
	}
	out := make([]GateResult, 0, len(gates))
	for _, gate := range gates {
		g := GateResult{Gate: gate}
		for _, score := range stats.Scores {
			if score.Name == gate.ScorerName && status == "completed" && total > 0 && score.Count == total && score.AvgScore != nil {
				g.Actual = score.AvgScore
				g.Passed = *g.Actual >= gate.Minimum
				break
			}
		}
		out = append(out, g)
	}
	return out
}

var (
	ErrEvaluationChanged = errors.New("this evaluation changed while you were editing it. Reload it and try again")
	ErrInvalidEvaluation = errors.New("invalid evaluation")
)

func invalidEvaluation(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidEvaluation, reason)
}

// ValidateDefinition is shared by manual, API and scheduled launches.
// Resolve every reference through the authenticated tenant. Unsupported
// targets must never produce a score from the answer key.
func ValidateDefinition(ctx context.Context, db *sqlx.DB, rec *EvalScheduleRecord, launching bool) error {
	rec.Name = strings.TrimSpace(rec.Name)
	rec.EvalTargetID = strings.TrimSpace(rec.EvalTargetID)
	if rec.TenantID == "" || rec.Name == "" || len(rec.Name) > 512 || rec.DatasetID == "" {
		return invalidEvaluation("provide a name and a dataset")
	}
	// Historical SDK and CLI names refer to a chat model.
	if rec.EvalTargetType == "chat" || rec.EvalTargetType == "completion" {
		rec.EvalTargetType = "model"
	}
	if rec.EvalTargetType != "model" {
		return invalidEvaluation("choose a model or a prompt with a model")
	}
	config := parseEvalConfig(rec.EvalConfig)
	if rec.EvalTargetID == "" {
		model, _ := config["model"].(string)
		rec.EvalTargetID = strings.TrimSpace(model)
	}
	if rec.EvalTargetID == "" || len(rec.EvalTargetID) > 255 {
		return invalidEvaluation("choose a model")
	}
	if len(rec.EvalConfig) > 0 && config == nil {
		return invalidEvaluation("evaluation settings must be an object")
	}
	if err := validateModelConfig(config); err != nil {
		return err
	}
	var exists, hasItems bool
	version := datasetVersionIDFromEvalConfig(rec.EvalConfig)
	err := db.QueryRowContext(ctx, `
        SELECT EXISTS(SELECT 1 FROM datasets d WHERE d.tenant_id=$1 AND d.id=$2 AND d.archived_at IS NULL
                AND ($3::text='' OR EXISTS(SELECT 1 FROM dataset_versions v WHERE v.tenant_id=$1 AND v.dataset_id=d.id AND v.id=$3))),
            CASE WHEN $3::text='' THEN EXISTS(SELECT 1 FROM dataset_items WHERE tenant_id=$1 AND dataset_id=$2 AND status='active')
            ELSE EXISTS(SELECT 1 FROM dataset_version_items WHERE tenant_id=$1 AND dataset_version_id=$3) END`,
		rec.TenantID, rec.DatasetID, version).Scan(&exists, &hasItems)
	if err != nil {
		return err
	}
	if !exists {
		return invalidEvaluation("dataset or version unavailable")
	}
	if !hasItems && (launching || rec.Enabled || version != "") {
		return invalidEvaluation("add examples to the dataset before running it")
	}
	configs, err := (&Runner{db: db}).loadScoreConfigs(ctx, rec.TenantID, rec.ScorerConfigIDs)
	if err != nil {
		return err
	}
	if len(configs) != len(rec.ScorerConfigIDs) {
		return invalidEvaluation("each selected scorer must be active and unique")
	}
	byID := make(map[string]ScoreConfig, len(configs))
	for _, c := range configs {
		if err := ValidateAutomatedScorer(c); err != nil {
			return invalidEvaluation(err.Error())
		}
		byID[c.ID] = c
	}
	var gates []Gate
	if len(rec.PassGates) > 0 {
		if err := json.Unmarshal(rec.PassGates, &gates); err != nil {
			return invalidEvaluation("invalid pass criteria")
		}
	}
	seen := map[string]bool{}
	for i, g := range gates {
		c, ok := byID[g.ScorerConfigID]
		if !ok || seen[g.ScorerConfigID] || effectiveOutputType(c) == "categorical" {
			return invalidEvaluation("each minimum must refer to a different numeric or yes/no scorer")
		}
		if math.IsNaN(g.Minimum) || math.IsInf(g.Minimum, 0) || g.Minimum < 0 || g.Minimum > 1 {
			return invalidEvaluation("minimum scores must be between 0 and 1")
		}
		seen[g.ScorerConfigID] = true
		gates[i].ScorerName = c.Name
	}
	if len(gates) == 0 {
		rec.PassGates = []byte("[]")
	} else {
		rec.PassGates, err = json.Marshal(gates)
	}
	return err
}

// SaveEvaluation promotes the existing schedule record to a versioned
// definition. No copies of a schedule to keep in sync, and no backfill.
func SaveEvaluation(ctx context.Context, db *sqlx.DB, rec *EvalScheduleRecord) error {
	if len(rec.ScorerConfigIDs) == 0 {
		return invalidEvaluation("select at least one automated scorer")
	}
	return saveDefinition(ctx, db, rec)
}

func saveDefinition(ctx context.Context, db *sqlx.DB, rec *EvalScheduleRecord) error {
	if rec.Timezone == "" {
		rec.Timezone = "UTC"
	}
	rec.CronExpression = strings.TrimSpace(rec.CronExpression)
	var next *time.Time
	if rec.CronExpression != "" {
		s := Scheduler{parser: cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)}
		when, err := s.computeNextRun(rec.CronExpression, rec.Timezone, time.Now())
		if err != nil {
			return invalidEvaluation(err.Error())
		}
		if rec.Enabled {
			next = &when
		}
	} else if rec.Enabled {
		return invalidEvaluation("choose when this evaluation should run")
	}
	if len(rec.EvalConfig) == 0 {
		rec.EvalConfig = []byte("{}")
	}
	if err := ValidateDefinition(ctx, db, rec, false); err != nil {
		return err
	}
	create := rec.ID == ""
	if create {
		rec.ID = uuid.NewString()
	}
	args := []any{rec.ID, rec.TenantID, rec.Name, rec.Description, rec.DatasetID, rec.EvalTargetType, rec.EvalTargetID,
		string(rec.EvalConfig), rec.ScorerConfigIDs, rec.CronExpression, rec.Timezone, rec.Enabled, next, string(rec.PassGates)}
	if create {
		return db.QueryRowContext(ctx, `
            INSERT INTO eval_schedules (id,tenant_id,name,description,dataset_id,eval_target_type,eval_target_id,
                eval_config,scorer_config_ids,cron_expression,timezone,enabled,next_run_at,pass_gates)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING revision`, args...).Scan(&rec.Revision)
	}
	// Keep dataset identity fixed so a baseline never silently crosses datasets.
	err := db.QueryRowContext(ctx, `
        UPDATE eval_schedules SET name=$3,description=$4,eval_target_type=$6,eval_target_id=$7,
            eval_config=$8,scorer_config_ids=$9,cron_expression=$10,timezone=$11,enabled=$12,
            next_run_at=$13,pass_gates=$14,revision=revision+1,schedule_error='',updated_at=NOW()
        WHERE id=$1 AND tenant_id=$2 AND dataset_id=$5 AND revision=$15 RETURNING revision`, append(args, rec.Revision)...).Scan(&rec.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrEvaluationChanged
	}
	return err
}

type EvaluationOverview struct {
	EvalScheduleRecord
	LatestRunID   string `db:"latest_run_id"`
	BaselineRunID string `db:"baseline_run_id"`
	RunCount      int32  `db:"run_count"`
}

// Fetch the latest run per definition, including those outside the first
// page of global run history. The tenant/schedule index covers both lookups.
func ListEvaluations(ctx context.Context, db *sqlx.DB, tenant, id, dataset, prompt string, limit, offset int) ([]EvaluationOverview, int32, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		return nil, 0, invalidEvaluation("invalid offset")
	}
	const filter = ` FROM eval_schedules e WHERE e.tenant_id=$1 AND ($2::text='' OR e.id=$2) AND ($3::text='' OR e.dataset_id=$3)
        AND ($4::text='' OR e.eval_config->>'prompt_id'=$4)`
	args := []any{tenant, id, dataset, prompt}
	var total int32
	if err := db.GetContext(ctx, &total, `SELECT count(*)`+filter, args...); err != nil {
		return nil, 0, err
	}
	var records []EvaluationOverview
	err := db.SelectContext(ctx, &records, `SELECT `+evalScheduleColumns+`,
        COALESCE((SELECT r.id FROM eval_runs r WHERE r.tenant_id=e.tenant_id AND r.schedule_id=e.id ORDER BY r.created_at DESC,r.id DESC LIMIT 1),'') AS latest_run_id,
        COALESCE((SELECT r.id FROM eval_runs r WHERE r.tenant_id=e.tenant_id AND r.schedule_id=e.id AND r.is_baseline AND r.status='completed' ORDER BY r.updated_at DESC LIMIT 1),'') AS baseline_run_id,
        (SELECT count(*) FROM eval_runs r WHERE r.tenant_id=e.tenant_id AND r.schedule_id=e.id) AS run_count`+filter+
		` ORDER BY e.updated_at DESC,e.id LIMIT $5 OFFSET $6`, append(args, limit, offset)...)
	return records, total, err
}

// Load run summaries without pulling the private scorer snapshot into an RPC.
func LatestRunIDs(rows []EvaluationOverview) pq.StringArray {
	ids := make(pq.StringArray, 0, len(rows))
	for _, row := range rows {
		if row.LatestRunID != "" {
			ids = append(ids, row.LatestRunID)
		}
	}
	return ids
}

// ActivityPoint is the small subset the history strip needs. Never fetch
// examples, model responses, prompt text or scorer code for this view.
type ActivityPoint struct {
	RunNumber     int32     `db:"run_number"`
	ID            string    `db:"id"`
	EvaluationID  string    `db:"schedule_id"`
	Status        string    `db:"status"`
	CreatedAt     time.Time `db:"created_at"`
	HasRegression bool      `db:"regressed"`
	BelowMinimum  bool      `db:"-"`
}

func RecentActivity(ctx context.Context, db *sqlx.DB, tenant string, records []EvaluationOverview) (map[string][]ActivityPoint, error) {
	ids := make([]string, 0, len(records))
	for _, e := range records {
		if e.RunCount > 0 {
			ids = append(ids, e.ID)
		}
	}
	result := make(map[string][]ActivityPoint, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []struct {
		ActivityPoint
		Total   int32  `db:"total_items"`
		Gates   []byte `db:"pass_gates"`
		Summary []byte `db:"score_summary"`
	}
	err := db.SelectContext(ctx, &rows, `SELECT r.* FROM unnest($2::text[]) AS key(id)
    CROSS JOIN LATERAL (
        SELECT id, schedule_id, run_number, status, created_at, total_items, pass_gates, score_summary,
               COALESCE(regression_result->>'has_regression'='true',false) AS regressed
        FROM eval_runs WHERE tenant_id=$1 AND schedule_id=key.id
        ORDER BY created_at DESC, id DESC LIMIT 12
    ) r ORDER BY r.schedule_id, r.created_at, r.id`, tenant, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Status == "completed" {
			for _, g := range GateResults(row.Gates, row.Summary, row.Total, row.Status) {
				if !g.Passed {
					row.BelowMinimum = true
					break
				}
			}
		}
		result[row.EvaluationID] = append(result[row.EvaluationID], row.ActivityPoint)
	}
	return result, nil
}
