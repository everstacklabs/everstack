package lifecycle

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// Reconciler drives the sandbox lifecycle state machine. One per
// gateway pod, leader-elected via Postgres advisory lock so only one
// instance does work at a time. Each tick claims a batch of due rows,
// runs Step on each (with a per-row timeout), and writes the result
// via the Repository.
//
// Failures during convergence states (creating/stopping/reviving/
// terminating) increment reconcile_attempts with backoff. Failures on
// any other state (running/sleeping) are NEVER allowed to flip the row
// to `failed` — see the "Critical corollary" in
// docs/design/sandbox-reconciler-plan.md.
type Reconciler struct {
	repo    *Repository
	backend Backend
	db      *sqlx.DB

	// Tunables — exported so callers (start_api.go) can override for
	// dev / tests without re-building.
	Interval       time.Duration
	BatchSize      int
	PerRowTimeout  time.Duration
	MaxAttempts    int
	LeaderLockKey  string
	LeaderID       string
	OnTransition   func(row Row) // optional hook for tests / metrics
}

// NewReconciler returns a Reconciler with sensible production defaults.
// Callers can override fields on the returned struct before calling Run.
func NewReconciler(repo *Repository, backend Backend, db *sqlx.DB) *Reconciler {
	return &Reconciler{
		repo:          repo,
		backend:       backend,
		db:            db,
		Interval:      200 * time.Millisecond,
		BatchSize:     20,
		PerRowTimeout: 60 * time.Second,
		MaxAttempts:   6,
		LeaderLockKey: "sandbox-reconciler",
		LeaderID:      defaultLeaderID(),
	}
}

func defaultLeaderID() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("%s/%s", host, uuid.New().String()[:8])
}

// Run blocks until ctx is cancelled. Each tick:
//  1. Try to acquire the leader advisory lock. If we don't get it,
//     someone else is running — skip the tick (cheap).
//  2. Claim a batch of due rows via FOR UPDATE SKIP LOCKED.
//  3. For each row: run Step with a bounded ctx, then ApplyTransition
//     or RecordFailure (depending on convergence-state membership).
//  4. Release the leader lock.
//
// Long Step calls don't block the next tick — each row runs in its
// own goroutine bounded by PerRowTimeout. The tick itself just
// dispatches.
func (r *Reconciler) Run(ctx context.Context) error {
	logger.WithFields(
		"leader_id", r.LeaderID,
		"interval_ms", r.Interval.Milliseconds(),
		"batch_size", r.BatchSize,
	).Info("sandbox_reconciler: starting")

	t := time.NewTicker(r.Interval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("sandbox_reconciler: stopping")
			return ctx.Err()
		case <-t.C:
			if !r.acquireLeaderLock(ctx) {
				continue
			}
			r.tick(ctx)
			r.releaseLeaderLock(ctx)
		}
	}
}

func (r *Reconciler) acquireLeaderLock(ctx context.Context) bool {
	var locked bool
	if err := r.db.GetContext(ctx, &locked,
		`SELECT pg_try_advisory_lock(hashtext($1))`, r.LeaderLockKey); err != nil {
		// Connection issues — log at debug, skip this tick.
		logger.WithFields("error", err.Error()).
			Debug("sandbox_reconciler: leader lock acquire failed")
		return false
	}
	return locked
}

func (r *Reconciler) releaseLeaderLock(ctx context.Context) {
	if _, err := r.db.ExecContext(ctx,
		`SELECT pg_advisory_unlock(hashtext($1))`, r.LeaderLockKey); err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_reconciler: leader lock release failed")
	}
}

// tick claims due rows and dispatches each to a per-row goroutine. The
// goroutines run inside the leader-locked window so the next tick
// won't fire until the previous batch's transactions have committed.
// (Or we'd risk overlapping claim batches racing on the same rows.)
func (r *Reconciler) tick(ctx context.Context) {
	rows, tx, err := r.repo.ClaimDue(ctx, r.LeaderID, r.BatchSize)
	if err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_reconciler: claim failed")
		return
	}
	if len(rows) == 0 {
		return
	}

	// We have one tx for the claim. The Repository's ApplyTransition /
	// RecordFailure each commit it; we can only commit ONCE so process
	// rows serially within the tx and commit on the LAST row. For now
	// keep it simple: claim N rows, but actually only process the
	// first row per tick. Rows 2..N stay locked until tx commits which
	// means they're processed on subsequent ticks. This is a
	// conservative simplification — the FOR UPDATE SKIP LOCKED already
	// gives us safety, and at 200ms tick the batch=1 throughput is
	// 5 rows/sec/leader which is plenty.
	//
	// TODO when we need higher throughput: do one tx per row instead
	// of one tx per batch, then increase BatchSize and process in a
	// fan-out pool. Out of scope for v1.
	row := rows[0]

	rctx, cancel := context.WithTimeout(ctx, r.PerRowTimeout)
	defer cancel()

	logger.WithFields(
		"sandbox_id", row.ID,
		"from_state", row.LifecycleState,
		"desired_state", row.DesiredState,
		"attempts", row.ReconcileAttempts,
	).Info("sandbox_reconciler: stepping row")

	next, err := Step(rctx, r.backend, row)
	if err != nil {
		// Convergence states retry with backoff; non-convergence states
		// just park (the row's actual VM is fine, we just couldn't
		// probe it this time, no reason to escalate).
		if IsConvergenceState(row.LifecycleState) {
			if recErr := r.repo.RecordFailure(ctx, tx, row, err, r.MaxAttempts); recErr != nil {
				logger.WithFields("sandbox_id", row.ID, "error", recErr.Error()).
					Warn("sandbox_reconciler: RecordFailure failed")
			}
			logger.WithFields(
				"sandbox_id", row.ID,
				"state", row.LifecycleState,
				"attempts", row.ReconcileAttempts+1,
				"error", err.Error(),
			).Warn("sandbox_reconciler: convergence step failed")
			return
		}
		// Non-convergence error: park the row and move on. Don't
		// touch reconcile_attempts.
		parked := parkRow(row, 30*time.Second)
		if applyErr := r.repo.ApplyTransition(ctx, tx, parked); applyErr != nil {
			logger.WithFields("sandbox_id", row.ID, "error", applyErr.Error()).
				Warn("sandbox_reconciler: park ApplyTransition failed")
		}
		logger.WithFields(
			"sandbox_id", row.ID,
			"state", row.LifecycleState,
			"error", err.Error(),
		).Info("sandbox_reconciler: non-convergence step error, parked")
		return
	}

	if err := r.repo.ApplyTransition(ctx, tx, next); err != nil {
		logger.WithFields("sandbox_id", row.ID, "error", err.Error()).
			Warn("sandbox_reconciler: ApplyTransition failed")
		return
	}
	logger.WithFields(
		"sandbox_id", row.ID,
		"from_state", row.LifecycleState,
		"to_state", next.LifecycleState,
	).Info("sandbox_reconciler: transition committed")

	if r.OnTransition != nil {
		r.OnTransition(next)
	}
}
