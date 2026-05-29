package lifecycle

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
)

// ArchiveChecker runs two sweeps on a fixed cadence:
//
//  1. Archive sweep: sleeping sandboxes past their auto_archive_after_days
//     threshold transition to desired_state='archived'. The reconciler drives
//     sleeping→archiving→archived (no backend calls -- VM already gone).
//
//  2. Delete sweep: sandboxes in sleeping or archived states past their
//     auto_delete_after_days threshold transition to desired_state='terminated'.
//
// Decoupled from the Reconciler by design: policy decisions here;
// state machine transitions in step.go.
type ArchiveChecker struct {
	db        *sqlx.DB
	repo      *Repository
	leaderKey string

	Interval time.Duration
}

// NewArchiveChecker returns an ArchiveChecker with defaults.
func NewArchiveChecker(db *sqlx.DB, repo *Repository) *ArchiveChecker {
	return &ArchiveChecker{
		db:        db,
		repo:      repo,
		leaderKey: "sandbox-archive-checker",
		Interval:  5 * time.Minute,
	}
}

// Run blocks until ctx is cancelled.
func (c *ArchiveChecker) Run(ctx context.Context) error {
	logger.WithFields("interval_m", c.Interval.Minutes()).
		Info("sandbox_archive_checker: starting")

	t := time.NewTicker(c.Interval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("sandbox_archive_checker: stopping")
			return ctx.Err()
		case <-t.C:
			if !c.acquireLeaderLock(ctx) {
				continue
			}
			c.tickArchive(ctx)
			c.tickDelete(ctx)
			c.releaseLeaderLock(ctx)
		}
	}
}

func (c *ArchiveChecker) acquireLeaderLock(ctx context.Context) bool {
	var locked bool
	if err := c.db.GetContext(ctx, &locked,
		`SELECT pg_try_advisory_lock(hashtext($1))`, c.leaderKey); err != nil {
		return false
	}
	return locked
}

func (c *ArchiveChecker) releaseLeaderLock(ctx context.Context) {
	_, _ = c.db.ExecContext(ctx,
		`SELECT pg_advisory_unlock(hashtext($1))`, c.leaderKey)
}

// tickArchive finds sleeping sandboxes past auto_archive_after_days and
// transitions them to desired_state='archived'.
func (c *ArchiveChecker) tickArchive(ctx context.Context) {
	// stopped_at records when the VM was stopped (set during stopping→sleeping).
	// We use it to measure how long the sandbox has been in the sleeping state.
	const q = `
		SELECT id, tenant_id
		FROM sandbox_instances
		WHERE lifecycle_state          = 'sleeping'
		  AND desired_state            = 'sleeping'
		  AND COALESCE(persistent, false) = false
		  AND auto_archive_after_days  > 0
		  AND stopped_at IS NOT NULL
		  AND stopped_at < NOW() - make_interval(days => auto_archive_after_days)
		LIMIT 100`

	type row struct {
		ID       string `db:"id"`
		TenantID string `db:"tenant_id"`
	}
	var rows []row
	if err := c.db.SelectContext(ctx, &rows, q); err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_archive_checker: archive query failed")
		return
	}
	for _, r := range rows {
		if err := c.repo.SetDesiredState(ctx, r.ID, DesireArchived); err != nil {
			logger.WithFields("sandbox_id", r.ID, "error", err.Error()).
				Warn("sandbox_archive_checker: archive SetDesiredState failed")
			continue
		}
		logger.WithFields("sandbox_id", r.ID, "tenant_id", r.TenantID).
			Info("sandbox_archive_checker: marked for archive")
	}
}

// tickDelete finds sleeping or archived sandboxes past auto_delete_after_days
// and transitions them to desired_state='terminated'.
//
// For sleeping rows: elapsed time measured from stopped_at.
// For archived rows: elapsed time measured from archived_at.
func (c *ArchiveChecker) tickDelete(ctx context.Context) {
	const q = `
		SELECT id, tenant_id
		FROM sandbox_instances
		WHERE lifecycle_state IN ('sleeping', 'archived')
		  AND desired_state   IN ('sleeping', 'archived')
		  AND COALESCE(persistent, false) = false
		  AND auto_delete_after_days >= 0
		  AND (
		      (lifecycle_state = 'sleeping'
		          AND stopped_at IS NOT NULL
		          AND stopped_at < NOW() - make_interval(days => auto_delete_after_days))
		   OR (lifecycle_state = 'archived'
		          AND archived_at IS NOT NULL
		          AND archived_at < NOW() - make_interval(days => auto_delete_after_days))
		  )
		LIMIT 100`

	type row struct {
		ID       string `db:"id"`
		TenantID string `db:"tenant_id"`
	}
	var rows []row
	if err := c.db.SelectContext(ctx, &rows, q); err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_archive_checker: delete query failed")
		return
	}
	for _, r := range rows {
		if err := c.repo.SetDesiredState(ctx, r.ID, DesireTerminated); err != nil {
			logger.WithFields("sandbox_id", r.ID, "error", err.Error()).
				Warn("sandbox_archive_checker: delete SetDesiredState failed")
			continue
		}
		logger.WithFields("sandbox_id", r.ID, "tenant_id", r.TenantID).
			Info("sandbox_archive_checker: marked for auto-delete")
	}
}
