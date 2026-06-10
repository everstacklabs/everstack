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

	mock.ExpectBegin()
	tx, err := xdb.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}

	mock.ExpectExec(`(?s)UPDATE sandbox_instances.*stopped_at\s*=\s*CASE.*WHEN \$2::text = 'sleeping' THEN NOW\(\).*WHEN \$2::text = 'running' THEN NULL.*archived_at\s*=\s*CASE.*WHEN \$2::text = 'archived' THEN NOW\(\).*WHEN \$2::text = 'running' THEN NULL`).
		WithArgs(
			next.ID,
			next.LifecycleState,
			next.Status,
			next.DesiredState,
			next.ContainerID,
			next.AgentTarget,
			next.Error,
			next.ReconcileAfter,
		).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := repo.ApplyTransition(ctx, tx, next); err != nil {
		t.Fatalf("ApplyTransition: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}
