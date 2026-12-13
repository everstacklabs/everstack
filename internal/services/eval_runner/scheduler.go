package eval_runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/robfig/cron/v3"

	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/retention"
)

// Scheduler polls eval_schedules and creates eval runs when due.
type ScheduledLaunch func(ctx context.Context, tenantID, evaluationID, runID string, revision int32) error

type Scheduler struct {
	launch       ScheduledLaunch
	db           *sqlx.DB
	pollInterval time.Duration
	parser       cron.Parser
	leaderKey    string
	tenantGate   tenantGate
}

// SetTenantActiveFn installs the check that skips paused tenants. A paused
// tenant's due schedules create no eval run; their next_run_at is advanced to
// the next future slot exactly as a normal run would, so they neither stay
// due forever nor fire a backlog burst on resume. nil treats every tenant as
// active. Safe for concurrent use.
func (s *Scheduler) SetTenantActiveFn(fn func(ctx context.Context, tenantID string) bool) {
	s.tenantGate.set(fn)
}

// StartScheduler creates and starts the eval scheduler polling loop.
func StartScheduler(ctx context.Context, db *sqlx.DB, launch ScheduledLaunch, active TenantActiveFunc) *Scheduler {
	s := &Scheduler{
		launch:       launch,
		db:           db,
		pollInterval: 30 * time.Second,
		parser:       cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow),
		leaderKey:    "eval-runner-scheduler",
	}
	s.SetTenantActiveFn(active)
	go s.run(ctx)
	logger.Info("eval scheduler started")
	return s
}

func (s *Scheduler) run(ctx context.Context) {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()

	// Run once immediately on startup
	s.tick(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

type scheduleRow struct {
	Revision        int32          `db:"revision"`
	Due             sql.NullTime   `db:"next_run_at"`
	ID              string         `db:"id"`
	TenantID        string         `db:"tenant_id"`
	Name            string         `db:"name"`
	DatasetID       string         `db:"dataset_id"`
	EvalTargetType  string         `db:"eval_target_type"`
	EvalTargetID    string         `db:"eval_target_id"`
	EvalConfig      []byte         `db:"eval_config"`
	ScorerConfigIDs pq.StringArray `db:"scorer_config_ids"`
	CronExpression  string         `db:"cron_expression"`
	Timezone        string         `db:"timezone"`
}

func (s *Scheduler) tick(ctx context.Context) {
	lockConn, locked := s.acquireLeaderLock(ctx)
	if !locked {
		return
	}
	defer s.releaseLeaderLock(context.Background(), lockConn)

	now := time.Now().UTC()

	var schedules []scheduleRow
	err := s.db.SelectContext(ctx, &schedules, `
		SELECT id, tenant_id, name, dataset_id, eval_target_type, eval_target_id,
			eval_config, scorer_config_ids, cron_expression, timezone,revision,next_run_at
		FROM eval_schedules
		WHERE enabled = TRUE AND cron_expression <> '' AND (next_run_at IS NULL OR next_run_at <= $1)
	`, now)
	if err != nil {
		logger.WithError(err).Error("scheduler: list due schedules")
		return
	}

	for _, sched := range schedules {
		if err := s.executeSchedule(ctx, sched, now); err != nil {
			logger.WithError(err).Error("scheduler: execute schedule ", sched.ID)
		}
	}
}

func (s *Scheduler) acquireLeaderLock(ctx context.Context) (*sqlx.Conn, bool) {
	conn, err := s.db.Connx(ctx)
	if err != nil {
		logger.WithError(err).Warn("scheduler: open leader lock connection")
		return nil, false
	}
	var locked bool
	if err := conn.GetContext(ctx, &locked, `SELECT pg_try_advisory_lock(hashtext($1))`, s.leaderKey); err != nil {
		_ = conn.Close()
		logger.WithError(err).Warn("scheduler: acquire leader lock")
		return nil, false
	}
	if !locked {
		_ = conn.Close()
		return nil, false
	}
	return conn, true
}

func (s *Scheduler) releaseLeaderLock(ctx context.Context, conn *sqlx.Conn) {
	if conn == nil {
		return
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, s.leaderKey); err != nil {
		logger.WithError(err).Warn("scheduler: release leader lock")
	}
}

func (s *Scheduler) executeSchedule(ctx context.Context, sched scheduleRow, now time.Time) error {
	ctx = contextkeys.WithTenantID(ctx, sched.TenantID)
	if retention.Enabled(ctx) {
		return retention.ErrContentPersistence
	}
	// Validate the schedule before creating a run. An invalid expression or
	// timezone must not leave behind an uncorrelated pending run.
	nextRun, err := s.computeNextRun(sched.CronExpression, sched.Timezone, now)
	if err != nil {
		logger.WithError(err).Warn("scheduler: bad cron for schedule ", sched.ID)
		if _, updateErr := s.db.ExecContext(ctx, `UPDATE eval_schedules SET enabled = FALSE, updated_at = NOW() WHERE id = $1 AND tenant_id=$2 AND revision=$3`, sched.ID, sched.TenantID, sched.Revision); updateErr != nil {
			return fmt.Errorf("disable invalid eval schedule: %w", updateErr)
		}
		return nil
	}

	if !s.tenantGate.active(ctx, sched.TenantID) {
		logger.WithFields("tenant_id", sched.TenantID, "schedule_id", sched.ID).
			Info("scheduler: tenant paused, skipping eval schedule")
		if _, err := s.db.ExecContext(ctx, `
		UPDATE eval_schedules
		SET next_run_at = $2, updated_at = NOW()
		WHERE id = $1 AND tenant_id=$3 AND revision=$4
	`, sched.ID, nextRun, sched.TenantID, sched.Revision); err != nil {
			return fmt.Errorf("advance paused eval schedule: %w", err)
		}
		return nil
	}

	// A scheduled run is an eval run. On a managed gateway, an organization
	// at its monthly EVAL_RUNS_MONTHLY cap skips this occurrence: the schedule
	// stays enabled and fires again at its next time. Self-hosted schedules
	// are unchanged.
	limitCtx := enterprise.WithServerResolvedTenant(ctx, sched.TenantID)
	limitSlot, err := enterprise.ReserveLimitSlot(limitCtx, s.db, enterprise.LicenseMonitorFromContext(limitCtx),
		enterprise.EvalRunsMonthlyLimit(sched.TenantID, now).Managed())
	if err != nil {
		if !errors.Is(err, enterprise.ErrResourceLimit) {
			return fmt.Errorf("check eval run limit: %w", err)
		}
		logger.WithFields("tenant_id", sched.TenantID, "schedule_id", sched.ID).
			Info("scheduler: monthly eval run limit reached, skipping this occurrence")
		if _, updateErr := s.db.ExecContext(ctx, `
		UPDATE eval_schedules
		SET next_run_at = $2, updated_at = NOW()
		WHERE id = $1 AND tenant_id=$3 AND revision=$4
	`, sched.ID, nextRun, sched.TenantID, sched.Revision); updateErr != nil {
			return fmt.Errorf("advance capped eval schedule: %w", updateErr)
		}
		return nil
	}
	defer limitSlot.Release()

	// An occurrence has a stable identity even after a crash between
	// dispatch and advancing the timer. Replaying the projection is safe.
	runID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("%s/%s/%d/%d", sched.TenantID, sched.ID, sched.Revision, sched.Due.Time.UnixNano()))).String()
	if s.launch == nil {
		return errors.New("scheduled evaluation dispatcher unavailable")
	}
	err = s.launch(limitCtx, sched.TenantID, sched.ID, runID, sched.Revision)
	if err != nil {
		// A definition may have gone stale after a dataset or scorer was
		// archived. Surface the problem and skip only this occurrence.
		reason := "The scheduled run could not start. Check its dataset and scorers."
		if errors.Is(err, ErrInvalidEvaluation) {
			reason = err.Error()
		}
		if _, saveErr := s.db.ExecContext(ctx, `UPDATE eval_schedules SET schedule_error=$2,next_run_at=$3,updated_at=NOW()
            WHERE id=$1 AND tenant_id=$4 AND revision=$5`, sched.ID, reason, nextRun, sched.TenantID, sched.Revision); saveErr != nil {
			return saveErr
		}
		return err
	}
	limitSlot.Confirm(ctx)
	_, err = s.db.ExecContext(ctx, `
        UPDATE eval_schedules SET last_run_at = $2, next_run_at = $3, schedule_error='', updated_at = NOW()
        WHERE id = $1 AND tenant_id=$4 AND revision=$5
    `, sched.ID, now, nextRun, sched.TenantID, sched.Revision)
	return err
}

func datasetVersionIDFromEvalConfig(evalConfig []byte) string {
	var cfg map[string]interface{}
	if len(evalConfig) == 0 || json.Unmarshal(evalConfig, &cfg) != nil {
		return ""
	}
	if value, ok := cfg["dataset_version_id"].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func (s *Scheduler) computeNextRun(cronExpr, tz string, from time.Time) (time.Time, error) {
	schedule, err := s.parser.Parse(cronExpr)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse cron %q: %w", cronExpr, err)
	}

	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.Time{}, fmt.Errorf("load timezone %q: %w", tz, err)
	}

	next := schedule.Next(from.In(loc)).UTC()
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("cron %q has no future run time", cronExpr)
	}
	return next, nil
}

// --- Schedule CRUD ---

type EvalScheduleRecord struct {
	Revision        int32          `db:"revision" json:"revision"`
	PassGates       []byte         `db:"pass_gates" json:"pass_gates"`
	ScheduleError   string         `db:"schedule_error" json:"schedule_error"`
	ID              string         `db:"id" json:"id"`
	TenantID        string         `db:"tenant_id" json:"tenant_id"`
	Name            string         `db:"name" json:"name"`
	Description     string         `db:"description" json:"description"`
	DatasetID       string         `db:"dataset_id" json:"dataset_id"`
	EvalTargetType  string         `db:"eval_target_type" json:"eval_target_type"`
	EvalTargetID    string         `db:"eval_target_id" json:"eval_target_id"`
	EvalConfig      []byte         `db:"eval_config" json:"eval_config"`
	ScorerConfigIDs pq.StringArray `db:"scorer_config_ids" json:"scorer_config_ids"`
	CronExpression  string         `db:"cron_expression" json:"cron_expression"`
	Timezone        string         `db:"timezone" json:"timezone"`
	Enabled         bool           `db:"enabled" json:"enabled"`
	LastRunAt       sql.NullString `db:"last_run_at" json:"last_run_at"`
	NextRunAt       sql.NullString `db:"next_run_at" json:"next_run_at"`
	CreatedAt       string         `db:"created_at" json:"created_at"`
	UpdatedAt       string         `db:"updated_at" json:"updated_at"`
}

// evalScheduleColumns feeds EvalScheduleRecord from `eval_schedules`.
const evalScheduleColumns = `id, tenant_id, name, description, dataset_id, eval_target_type, eval_target_id,
	eval_config, scorer_config_ids, cron_expression, timezone, enabled, last_run_at, next_run_at,
	created_at, updated_at, revision, pass_gates, schedule_error`

func CreateSchedule(ctx context.Context, db *sqlx.DB, rec *EvalScheduleRecord) error {
	if rec.ID == "" {
		rec.ID = uuid.New().String()
	}
	if rec.Timezone == "" {
		rec.Timezone = "UTC"
	}

	// Validate cron expression
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	schedule, err := parser.Parse(rec.CronExpression)
	if err != nil {
		return fmt.Errorf("invalid cron expression %q: %w", rec.CronExpression, err)
	}

	loc, err := time.LoadLocation(rec.Timezone)
	if err != nil {
		return fmt.Errorf("invalid timezone %q: %w", rec.Timezone, err)
	}
	nextRun := schedule.Next(time.Now().In(loc)).UTC()
	if nextRun.IsZero() {
		return fmt.Errorf("cron expression %q has no future run time", rec.CronExpression)
	}

	rec.Enabled = true
	if err := ValidateDefinition(ctx, db, rec, false); err != nil {
		return err
	}
	if len(rec.EvalConfig) == 0 {
		rec.EvalConfig = []byte("{}")
	}
	_, err = db.ExecContext(ctx, `
        INSERT INTO eval_schedules (id, tenant_id, name, description, dataset_id,eval_target_type,eval_target_id,
            eval_config,scorer_config_ids,cron_expression,timezone,enabled,next_run_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,TRUE,$12)`,
		rec.ID, rec.TenantID, rec.Name, rec.Description, rec.DatasetID, rec.EvalTargetType, rec.EvalTargetID, string(rec.EvalConfig), rec.ScorerConfigIDs, rec.CronExpression, rec.Timezone, nextRun)
	return err
}

func GetSchedule(ctx context.Context, db *sqlx.DB, id, tenantID string) (*EvalScheduleRecord, error) {
	var rec EvalScheduleRecord
	err := db.GetContext(ctx, &rec, `
		SELECT `+evalScheduleColumns+` FROM eval_schedules WHERE id = $1 AND tenant_id = $2
	`, id, tenantID)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func ListSchedules(ctx context.Context, db *sqlx.DB, tenantID, datasetID string, limit, offset int) ([]EvalScheduleRecord, int, error) {
	q := `SELECT ` + evalScheduleColumns + ` FROM eval_schedules WHERE tenant_id = $1 AND cron_expression <> ''`
	countQ := `SELECT COUNT(*) FROM eval_schedules WHERE tenant_id = $1 AND cron_expression <> ''`
	args := []interface{}{tenantID}

	if datasetID != "" {
		q += ` AND dataset_id = $2`
		countQ += ` AND dataset_id = $2`
		args = append(args, datasetID)
	}

	var total int
	if err := db.GetContext(ctx, &total, countQ, args...); err != nil {
		return nil, 0, err
	}

	q += ` ORDER BY created_at DESC`
	if limit > 0 {
		q += fmt.Sprintf(` LIMIT %d OFFSET %d`, limit, offset)
	}

	var records []EvalScheduleRecord
	if err := db.SelectContext(ctx, &records, q, args...); err != nil {
		return nil, 0, err
	}
	return records, total, nil
}

func UpdateSchedule(ctx context.Context, db *sqlx.DB, id, tenantID string, updates map[string]interface{}) error {
	rec, err := GetSchedule(ctx, db, id, tenantID)
	if err != nil {
		return err
	}
	if val, ok := updates["name"].(string); ok {
		rec.Name = val
	}
	if val, ok := updates["description"].(string); ok {
		rec.Description = val
	}
	if val, ok := updates["cron_expression"].(string); ok {
		rec.CronExpression = val
	}
	if val, ok := updates["timezone"].(string); ok {
		rec.Timezone = val
	}
	if val, ok := updates["scorer_config_ids"].([]string); ok {
		rec.ScorerConfigIDs = val
	}
	if val, ok := updates["enabled"].(bool); ok {
		rec.Enabled = val
		if !val && len(updates) == 1 {
			_, err = db.ExecContext(ctx, `UPDATE eval_schedules SET enabled=FALSE,next_run_at=NULL,revision=revision+1,updated_at=NOW() WHERE id=$1 AND tenant_id=$2`, id, tenantID)
			return err
		}
	}
	return saveDefinition(ctx, db, rec)
}

func DeleteSchedule(ctx context.Context, db *sqlx.DB, id, tenantID string) error {
	_, err := db.ExecContext(ctx, `DELETE FROM eval_schedules WHERE id = $1 AND tenant_id = $2`, id, tenantID)
	return err
}
