package lifecycle

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestApplyTransitionMaintainsLifecycleTimestamps(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()

	xdb := sqlx.NewDb(db, "sqlmock")
	repo := NewRepository(xdb)
	ctx := context.Background()
	next := newRow(StateSleeping, DesireSleeping)
	next.ReconcileAfter = time.Now().Add(24 * time.Hour)

	// ApplyTransition opens its own tx (lease-guarded write-back); the
	// SQL must stamp stopped_at on sleeping, clear stopped_at and
	// archived_at on running, and clear the error breadcrumbs.
	mock.ExpectBegin()
	mock.ExpectExec(`(?s)UPDATE sandbox_instances.*error_reason\s*=\s*NULL.*stopped_at\s*=\s*CASE.*WHEN \$2::text = 'sleeping' THEN NOW\(\).*WHEN \$2::text = 'running'\s+THEN NULL.*archived_at\s*=\s*CASE.*WHEN \$2::text = 'archived' THEN NOW\(\).*WHEN \$2::text = 'running'\s+THEN NULL.*reconcile_locked_by = \$11`).
		WithArgs(
			next.ID,
			next.LifecycleState,
			next.Status,
			next.DesiredState,
			next.ContainerID,
			next.AgentTarget,
			next.Error,
			next.ReconcileAfter,
			next.WorkspaceSnapshotRef,
			next.WorkspaceArchiveRef,
			"leader-1",
		).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := repo.ApplyTransition(ctx, "leader-1", next); err != nil {
		t.Fatalf("ApplyTransition: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestApplyTransitionLostLease(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()

	xdb := sqlx.NewDb(db, "sqlmock")
	repo := NewRepository(xdb)
	next := newRow(StateSleeping, DesireSleeping)

	// Zero rows affected means another claimer owns the lease now; the
	// result must be discarded with ErrLeaseLost, not committed.
	mock.ExpectBegin()
	mock.ExpectExec(`(?s)UPDATE sandbox_instances`).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	err = repo.ApplyTransition(context.Background(), "leader-1", next)
	if err != ErrLeaseLost {
		t.Fatalf("want ErrLeaseLost, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}
