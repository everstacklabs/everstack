package lifecycle

import (
	"context"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// IdleChecker scans running sandboxes on a fixed cadence and writes
// desired_state='sleeping' on rows that have been idle past their
// retention window. The reconciler then converges them to the
// sleeping state on its next tick.
//
// Decoupled from the Reconciler by design: policy decisions ('is
// this row idle?') live here; state machine transitions
// ('running → stopping → sleeping') live in step.go. Mirrors Fly's
// flyd separation of lifecycle reconciler from idle policy.
//
// Critical corollary from the plan: this component CANNOT directly
// transition lifecycle_state. It can only write desired_state, which
// the reconciler picks up. That keeps the "running rows never enter
// the failure path" invariant intact — the worst this checker can do
// is mark a still-active row as sleeping, which the user can revive.
type IdleChecker struct {
	db        *sqlx.DB
	leaderKey string

	// Tunables.
	Interval           time.Duration // how often to scan
	AppsEnabled        bool
	AppCanaryTenant    string
	DefaultIdleMinutes int // tier fallback when row's auto_stop_minutes is NULL

	// SpecialCandidates returns candidates whose idle policy the SQL
	// pass cannot express: persistent troopers (active-session check +
	// plan-tier window) and keep-warm sandboxes (trigger check). The
	// manager implements this (IdleSleepCandidatesSpecial); the legacy
	// reaper's Pass 1 used to own these rows.
	SpecialCandidates func() []sandbox.IdleSleepCandidate

	// KeepAwake, when set, is asked about each idle row before it is
	// marked for sleep; true leaves the row running this tick. The manager
	// implements it (CodingAgentKeepsAwake): a coding agent still printing
	// in a terminal is work even when nobody types. It may exec into the
	// guest, so it runs before any row is locked, within KeepAwakeBudget.
	KeepAwake func(ctx context.Context, sandboxID string, lastUsedAt time.Time, idleWindow time.Duration) bool
	// KeepAwakeBudget bounds the time one tick spends in KeepAwake. Rows
	// not asked about in time wait for the next tick.
	KeepAwakeBudget time.Duration
	// BatchSize is how many idle rows one tick reads.
	BatchSize int
}

// NewIdleChecker returns an IdleChecker with sensible defaults.
// The 15 minute default auto-stop matches Daytona's; per-plan-tier
// overrides come in via SetIdleWindow / the row's own
// auto_stop_minutes.
func NewIdleChecker(db *sqlx.DB) *IdleChecker {
	return &IdleChecker{
		db:                 db,
		leaderKey:          "sandbox-idle-checker",
		Interval:           15 * time.Second,
		DefaultIdleMinutes: sandbox.DefaultAutoStopMinutes,
		KeepAwakeBudget:    10 * time.Second,
		BatchSize:          100,
	}
}

// Run blocks until ctx is cancelled. Each tick:
//  1. Acquire leader advisory lock (separate key from the reconciler
//     so the two can run on different pods if we ever scale out).
//  2. Find running rows whose last_used_at is older than their
//     effective idle window.
//  3. For each, write desired_state='sleeping' in the same transaction. The
//     reconciler picks up the change on its next tick (200ms).
func (i *IdleChecker) Run(ctx context.Context) error {
	logger.WithFields(
		"interval_s", i.Interval.Seconds(),
		"default_idle_minutes", i.DefaultIdleMinutes,
	).Info("sandbox_idle_checker: starting")

	t := time.NewTicker(i.Interval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("sandbox_idle_checker: stopping")
			return ctx.Err()
		case <-t.C:
			i.tick(ctx)
		}
	}
}

// tick scans for idle rows and bumps desired_state. The leader lock
// uses pg_try_advisory_xact_lock inside the scan transaction: the old
// session-scoped pg_try_advisory_lock acquired on one pooled
// connection and released on another, silently leaking the lock and
// disabling the checker once a second gateway pod existed.
//
// Idle window per row: auto_stop_minutes (NULL = the tier default
// passed in, 0 = auto-stop disabled). The legacy idle_retention_secs
// semantics had 0 meaning both "disabled" (legacy reaper) and "use
// default" (old query here); the minutes column makes them distinct.
//
// Explicit intervals also apply to persistent and keep-warm sandboxes.
// The manager supplies their tier-specific candidates only for unset intervals.
func (i *IdleChecker) tick(ctx context.Context) {
	tx, err := i.db.BeginTxx(ctx, nil)
	if err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_idle_checker: begin failed")
		return
	}
	defer func() { _ = tx.Rollback() }()

	var locked bool
	if err := tx.GetContext(ctx, &locked,
		`SELECT pg_try_advisory_xact_lock(hashtext($1))`, i.leaderKey); err != nil || !locked {
		return
	}

	var special []sandbox.IdleSleepCandidate
	if i.SpecialCandidates != nil {
		special = i.SpecialCandidates()
	}

	batch := i.BatchSize
	if batch <= 0 {
		batch = 100
	}
	// Newest idle first. Rows KeepAwake vouches for stay idle in the table
	// for hours and are the oldest, so they cannot fill the batch and
	// starve rows that just went idle.
	var onlyIDs []string // nil: no KeepAwake, every idle row may sleep
	if i.KeepAwake != nil {
		onlyIDs = i.rowsNotKeptAwake(ctx, tx, batch)
	}
	// The idle conditions are evaluated again here, under the row lock, so
	// a row used or woken while KeepAwake ran is not put to sleep.
	q := `SELECT id ` + i.idleRows() + `
		  AND ($4::text[] IS NULL OR si.id = ANY($4::text[]))
		ORDER BY last_used_at DESC
		LIMIT $5 FOR UPDATE OF si SKIP LOCKED`

	var rows []string
	if err := tx.SelectContext(ctx, &rows, q,
		StateRunning, DesireRunning, i.DefaultIdleMinutes, pq.Array(onlyIDs), batch); err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_idle_checker: query failed")
		return
	}
	// Hold each row lock until its sleep request is written, so a concurrent
	// settings update is ordered with respect to the idle decision.
	for _, id := range rows {
		if _, err := tx.ExecContext(ctx, setDesiredStateQuery, id, DesireSleeping, "idle_timeout"); err != nil {
			logger.WithError(err).Warn("sandbox_idle_checker: failed to mark idle sandbox")
			return
		}
	}
	for _, candidate := range special {
		// The manager can miss a settings write or activity from another
		// gateway replica. Check both against the row at the write itself.
		res, err := tx.ExecContext(ctx, setDesiredStateQuery+i.appSleepGuard("sandbox_instances")+` AND auto_stop_minutes IS NULL
			AND lifecycle_state = 'running' AND desired_state = 'running'
			AND (last_used_at IS NULL OR last_used_at < $4)`, candidate.ID, DesireSleeping, "idle_timeout", candidate.IdleBefore)
		if err != nil {
			logger.WithError(err).Warn("sandbox_idle_checker: failed to mark special candidate")
			return
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rows = append(rows, candidate.ID)
		}
	}
	if err := tx.Commit(); err != nil {
		logger.WithError(err).Warn("sandbox_idle_checker: commit failed")
		return
	}
	for _, id := range rows {
		logger.WithFields("sandbox_id", id).Info("sandbox_idle_checker: requested sleep after idle interval")
	}
}

// Keep manual routes awake for their published run, and managed routes
// through a pending build or recovery. Preserve the underlying idle policy.
func (i *IdleChecker) appSleepGuard(alias string) string {
	if !i.AppsEnabled {
		return ""
	}
	scope := ""
	if i.AppCanaryTenant != "" {
		scope = " AND a.tenant_id=" + pq.QuoteLiteral(i.AppCanaryTenant)
	}
	return fmt.Sprintf(` AND NOT EXISTS (SELECT 1 FROM sandbox_apps a
 WHERE a.sandbox_id=%[1]s.id
 AND a.incarnation=%[1]s.workspace_incarnation
 %[2]s AND a.tenant_id=COALESCE(NULLIF(%[1]s.instance_id,''),%[1]s.tenant_id)
 AND (a.pending_release IS NOT NULL OR (a.published AND a.keep_running AND a.run_id=%[1]s.workspace_run_id)))
 AND NOT EXISTS (SELECT 1 FROM sandbox_app_targets t
 JOIN sandbox_apps a ON a.active_release=t.release_id
 WHERE t.sandbox_id=%[1]s.id AND t.incarnation=%[1]s.workspace_incarnation
 %[2]s AND a.tenant_id=COALESCE(NULLIF(%[1]s.instance_id,''),%[1]s.tenant_id)
 AND t.wanted AND a.published AND a.keep_running)`, alias, scope)
}

func (i *IdleChecker) idleRows() string { return idleRowsFrom + i.appSleepGuard("si") }

// idleRowsFrom selects running rows idle past their window ($1 running,
// $2 desired running, $3 the default window in minutes). Explicit
// intervals also apply to persistent and keep-warm rows; without one,
// those come from SpecialCandidates instead.
const idleRowsFrom = `
		FROM sandbox_instances si
		WHERE lifecycle_state = $1
		  AND desired_state   = $2
		  AND (auto_stop_minutes IS NOT NULL OR (NOT COALESCE(persistent, false) AND NOT COALESCE(keep_warm, false)))
		  AND (NOT COALESCE(persistent, false) OR NOT EXISTS (
		      SELECT 1 FROM agent_sessions s WHERE (s.trooper_id::text = si.agent_id OR s.agent_id::text = si.agent_id)
		        AND s.status IN ('running','waiting_for_approval','waiting_for_user_input')))
		  AND (NOT COALESCE(keep_warm, false) OR (
		      NOT EXISTS (SELECT 1 FROM sandbox_webhooks w WHERE w.sandbox_id = si.id AND w.enabled AND w.auto_recreate)
		      AND NOT EXISTS (SELECT 1 FROM sandbox_crons c WHERE c.sandbox_id = si.id AND c.enabled AND c.auto_recreate)))
		  AND last_used_at IS NOT NULL
		  AND COALESCE(auto_stop_minutes, $3) > 0
		  AND last_used_at < NOW() - make_interval(mins => COALESCE(auto_stop_minutes, $3))`

// rowsNotKeptAwake reads the idle rows without locking them, asks
// KeepAwake about each within the budget, and returns the ones it did not
// vouch for. Never nil: rows it had no time to ask about are left out.
func (i *IdleChecker) rowsNotKeptAwake(ctx context.Context, tx *sqlx.Tx, batch int) []string {
	type idleRow struct {
		ID          string    `db:"id"`
		LastUsedAt  time.Time `db:"last_used_at"`
		IdleMinutes int       `db:"idle_minutes"`
	}
	var candidates []idleRow
	if err := tx.SelectContext(ctx, &candidates,
		`SELECT id, last_used_at, COALESCE(auto_stop_minutes, $3) AS idle_minutes `+i.idleRows()+`
		ORDER BY last_used_at DESC LIMIT $4`,
		StateRunning, DesireRunning, i.DefaultIdleMinutes, batch); err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_idle_checker: keep-awake candidate query failed")
		return []string{}
	}
	budget := i.KeepAwakeBudget
	if budget <= 0 {
		budget = 10 * time.Second
	}
	askCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	out := make([]string, 0, len(candidates))
	for _, row := range candidates {
		if askCtx.Err() != nil {
			break
		}
		if i.KeepAwake(askCtx, row.ID, row.LastUsedAt, time.Duration(row.IdleMinutes)*time.Minute) {
			continue
		}
		if askCtx.Err() != nil {
			// Cut short by the budget: the answer is not a real "no".
			break
		}
		out = append(out, row.ID)
	}
	return out
}

// SetIdleWindow lets callers override the default idle window for
// rows whose auto_stop_minutes is unset. Mostly useful for tests.
func (i *IdleChecker) SetIdleWindow(d time.Duration) {
	mins := int(d.Minutes())
	if mins < 1 {
		mins = 1
	}
	i.DefaultIdleMinutes = mins
}

// describe returns a one-line summary for log lines / metrics labels.
func (i *IdleChecker) describe() string {
	return fmt.Sprintf("IdleChecker{interval=%s default=%dm}",
		i.Interval, i.DefaultIdleMinutes)
}
