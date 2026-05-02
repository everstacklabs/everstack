package lifecycle

import (
	"context"
	"errors"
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

// defaultLeaderID builds a stable id for this gateway pod. Used only
// for the reconcile_locked_by fingerprint (operator visibility) — the
// leader election itself is keyed on LeaderLockKey, not LeaderID, so
// uniqueness here is informational, not semantic. Kept as
// hostname/full-uuid to make 'who held this lock last?' answerable
// by ops without reverse-engineering pod restart timelines.
func defaultLeaderID() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("%s/%s", host, uuid.New().String())
}

// Run blocks until ctx is cancelled. Each tick:
//  1. ClaimDue tries to acquire the leader xact-lock and claim one
//     due row. If another pod holds the lock, this tick is a no-op.
//  2. If a row is claimed, run Step on it with a bounded ctx, then
//     ApplyTransition or RecordFailure (depending on whether the
//     state is a convergence state).
//
// Step calls run synchronously in the tick goroutine and the leader
// lock is held for the full Step duration. This is intentional: we
// process one row per tick to keep the design simple, and the tx
// scope is naturally bounded by Step's PerRowTimeout. Throughput is
// ~1 row per Step duration (10–30s for fcagent.Create) per leader.
// Acceptable for the current sandbox volume; scale by adding pods
// (FOR UPDATE SKIP LOCKED makes that safe) before redesigning.
//
// A panic in Step or in the post-Step transition code is caught at
// the tick boundary so the reconciler goroutine survives bad rows.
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
			r.safeTick(ctx)
		}
	}
}

// safeTick wraps tick with a panic recovery. A panic anywhere in the
// state machine path (e.g., a nil deref in a backend) shouldn't take
// down the reconciler — the next tick fires 200ms later and tries
// again. The original row stays locked until its tx is rolled back,
// which the runtime does when our goroutine panics out of the Tx
// scope (sqlx.Tx finalizer + DB-side detection).
func (r *Reconciler) safeTick(ctx context.Context) {
	defer func() {
		if rec := recover(); rec != nil {
			logger.WithFields(
				"panic", fmt.Sprintf("%v", rec),
				"leader_id", r.LeaderID,
			).Error("sandbox_reconciler: recovered from panic in tick")
		}
	}()
	r.tick(ctx)
}

// tick claims one due row and processes it within the claim tx.
// The leader xact-lock and row-level FOR UPDATE lock are both
// released when the tx commits or rolls back inside ApplyTransition
// or RecordFailure.
func (r *Reconciler) tick(ctx context.Context) {
	rows, tx, err := r.repo.ClaimDue(ctx, r.LeaderLockKey, r.LeaderID, r.BatchSize)
	if err != nil {
		if errors.Is(err, ErrNotLeader) {
			// Another pod is the leader this tick — quiet skip.
			return
		}
		logger.WithFields("error", err.Error()).
			Warn("sandbox_reconciler: claim failed")
		return
	}
	if tx == nil {
		// Got the lock but nothing due. ClaimDue already rolled back.
		return
	}
	if len(rows) == 0 {
		_ = tx.Rollback()
		return
	}

	// We process one row per tick — the first claimed. Rows 2..N
	// were optimistically locked under FOR UPDATE SKIP LOCKED and
	// will be released when this tx finishes; the next tick claims
	// them again. With a 200ms tick that's a few hundred extra
	// micro-second SELECTs per second, which is negligible compared
	// to actual VM operations.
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
		// Convergence states retry with backoff; non-convergence
		// states just park (the row's actual VM is fine, we just
		// couldn't probe it this time, no reason to escalate).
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
