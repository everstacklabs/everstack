package lifecycle

import (
	"context"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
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
	repo      *Repository
	leaderKey string

	// Tunables.
	Interval        time.Duration // how often to scan
	DefaultIdleSecs int           // fallback when row's idle_retention_secs is 0
}

// NewIdleChecker returns an IdleChecker with sensible defaults.
func NewIdleChecker(db *sqlx.DB, repo *Repository) *IdleChecker {
	return &IdleChecker{
		db:              db,
		repo:            repo,
		leaderKey:       "sandbox-idle-checker",
		Interval:        15 * time.Second,
		DefaultIdleSecs: 1800, // 30 min
	}
}

// Run blocks until ctx is cancelled. Each tick:
//  1. Acquire leader advisory lock (separate key from the reconciler
//     so the two can run on different pods if we ever scale out).
//  2. Find running rows whose last_used_at is older than their
//     effective idle window.
//  3. For each, write desired_state='sleeping' via the repo. The
//     reconciler picks up the change on its next tick (200ms).
func (i *IdleChecker) Run(ctx context.Context) error {
	logger.WithFields(
		"interval_s", i.Interval.Seconds(),
		"default_idle_s", i.DefaultIdleSecs,
	).Info("sandbox_idle_checker: starting")

	t := time.NewTicker(i.Interval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("sandbox_idle_checker: stopping")
			return ctx.Err()
		case <-t.C:
			if !i.acquireLeaderLock(ctx) {
				continue
			}
			i.tick(ctx)
			i.releaseLeaderLock(ctx)
		}
	}
}

func (i *IdleChecker) acquireLeaderLock(ctx context.Context) bool {
	var locked bool
	if err := i.db.GetContext(ctx, &locked,
		`SELECT pg_try_advisory_lock(hashtext($1))`, i.leaderKey); err != nil {
		return false
	}
	return locked
}

func (i *IdleChecker) releaseLeaderLock(ctx context.Context) {
	_, _ = i.db.ExecContext(ctx,
		`SELECT pg_advisory_unlock(hashtext($1))`, i.leaderKey)
}

// tick scans for idle rows and bumps desired_state. Single SQL pass
// computes the idle window per row using the row's own
// idle_retention_secs (with the fallback for zero-valued rows).
//
// Important: persistent troopers (persistent=true) and rows with
// keep_warm=true are EXCLUDED here. The trooper layer manages those
// via its own resolver and a different cadence; double-managing
// would race.
func (i *IdleChecker) tick(ctx context.Context) {
	const q = `
		SELECT id, tenant_id
		FROM sandbox_instances
		WHERE lifecycle_state = $1
		  AND desired_state   = $2
		  AND COALESCE(persistent, false) = false
		  AND COALESCE(keep_warm,  false) = false
		  AND last_used_at IS NOT NULL
		  AND CASE
			WHEN COALESCE(idle_retention_secs, 0) > 0
				THEN last_used_at < NOW() - make_interval(secs => idle_retention_secs)
			ELSE last_used_at < NOW() - make_interval(secs => $3)
		  END
		LIMIT 100`

	type idleRow struct {
		ID       string `db:"id"`
		TenantID string `db:"tenant_id"`
	}
	var rows []idleRow
	if err := i.db.SelectContext(ctx, &rows, q,
		StateRunning, DesireRunning, i.DefaultIdleSecs); err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_idle_checker: query failed")
		return
	}
	if len(rows) == 0 {
		return
	}

	logger.WithFields("count", len(rows)).
		Info("sandbox_idle_checker: marking idle sandboxes for sleep")

	for _, row := range rows {
		if err := i.repo.SetDesiredState(ctx, row.ID, DesireSleeping); err != nil {
			logger.WithFields(
				"sandbox_id", row.ID,
				"tenant_id", row.TenantID,
				"error", err.Error(),
			).Warn("sandbox_idle_checker: SetDesiredState failed")
			continue
		}
		logger.WithFields(
			"sandbox_id", row.ID,
			"tenant_id", row.TenantID,
		).Info("sandbox_idle_checker: marked idle → desired_state=sleeping")
	}
}

// SetIdleWindow lets callers override the default idle window for
// rows whose idle_retention_secs is unset. Mostly useful for tests.
func (i *IdleChecker) SetIdleWindow(d time.Duration) {
	i.DefaultIdleSecs = int(d.Seconds())
}

// describe returns a one-line summary for log lines / metrics labels.
func (i *IdleChecker) describe() string {
	return fmt.Sprintf("IdleChecker{interval=%s default=%ds}",
		i.Interval, i.DefaultIdleSecs)
}
