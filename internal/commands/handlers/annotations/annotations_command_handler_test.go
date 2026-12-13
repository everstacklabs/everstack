package annotations

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/commands"
)

func newCommandHandlerTestDB(t *testing.T) (*AnnotationsCommandHandler, sqlmock.Sqlmock, func()) {
	t.Helper()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	xdb := sqlx.NewDb(db, "sqlmock")

	return NewAnnotationsCommandHandler(xdb), mock, func() {
		_ = xdb.Close()
	}
}

func expectReviewLock(mock sqlmock.Sqlmock, allowed bool) {
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"review_revision", "score_config_ids", "status"})
	if allowed {
		rows.AddRow(0, "{}", "in_progress")
	}
	mock.ExpectQuery(`(?s)SELECT i.review_revision, q.score_config_ids, i.status.*q.tenant_id=i.tenant_id.*i.tenant_id=\$2 AND \(i.assigned_to=\$3 OR i.assigned_to=''\).*ANY\(q.annotators\).*q.status='active'.*FOR UPDATE OF i`).
		WithArgs("item-1", "tenant-1", "user-1", false).WillReturnRows(rows)
	if !allowed {
		mock.ExpectRollback()
		return
	}
	mock.ExpectExec(`UPDATE annotation_queue_items.*WHERE id=\$1 AND tenant_id=\$2`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM annotation_item_scores WHERE queue_item_id = \$1 AND tenant_id = \$2`).WithArgs("item-1", "tenant-1").WillReturnResult(sqlmock.NewResult(0, 0))
}

func TestHandleSubmitAnnotationEnforcesAssignmentGuard(t *testing.T) {
	tests := []struct {
		name        string
		rows        int64
		wantErr     bool
		description string
	}{
		{
			name:        "assigned to another user denied",
			rows:        0,
			wantErr:     true,
			description: "zero rows is how Postgres reports the atomic assigned_to guard rejecting the caller",
		},
		{
			name:        "own or unassigned item allowed",
			rows:        1,
			description: "one row covers assigned_to=user or assigned_to='' because both satisfy the guarded WHERE clause",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, mock, cleanup := newCommandHandlerTestDB(t)
			defer cleanup()

			expectReviewLock(mock, tt.rows != 0)
			if !tt.wantErr {
				mock.ExpectCommit()
			}

			cmd := NewSubmitAnnotationCommand("tenant-1", "item-1", "user-1", nil, "user-1", "")
			events, err := handler.handleSubmitAnnotation(context.Background(), cmd)
			if tt.wantErr {
				if !errors.Is(err, ErrAnnotationItemPermissionDenied) {
					t.Fatalf("%s: error = %v, want ErrAnnotationItemPermissionDenied", tt.description, err)
				}
				if len(events) != 0 {
					t.Fatalf("events = %d, want 0", len(events))
				}
			} else {
				if err != nil {
					t.Fatalf("%s: error = %v, want nil", tt.description, err)
				}
				if len(events) != 1 {
					t.Fatalf("events = %d, want 1", len(events))
				}
			}

			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("unmet sql expectations: %v", err)
			}
		})
	}
}

func TestHandleSkipItemEnforcesAssignmentGuard(t *testing.T) {
	tests := []struct {
		name    string
		rows    int64
		wantErr bool
	}{
		{name: "assigned to another user denied", rows: 0, wantErr: true},
		{name: "own or unassigned item allowed", rows: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler, mock, cleanup := newCommandHandlerTestDB(t)
			defer cleanup()

			expectReviewLock(mock, tt.rows != 0)
			if !tt.wantErr {
				mock.ExpectCommit()
			}

			cmd := NewSkipItemCommand("tenant-1", "item-1", "user-1", "user-1", "")
			events, err := handler.handleSkipItem(context.Background(), cmd)
			if tt.wantErr {
				if !errors.Is(err, ErrAnnotationItemPermissionDenied) {
					t.Fatalf("error = %v, want ErrAnnotationItemPermissionDenied", err)
				}
				if len(events) != 0 {
					t.Fatalf("events = %d, want 0", len(events))
				}
			} else {
				if err != nil {
					t.Fatalf("error = %v, want nil", err)
				}
				if len(events) != 1 {
					t.Fatalf("events = %d, want 1", len(events))
				}
			}

			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("unmet sql expectations: %v", err)
			}
		})
	}
}

// Submitted scores are written to annotation_item_scores, tenant-scoped, in
// the same transaction that completes the item, and a score config of
// another tenant fails the submit as NotFound without writing anything.
func TestHandleSubmitAnnotationPersistsScores(t *testing.T) {
	t.Run("owned score config is written", func(t *testing.T) {
		handler, mock, cleanup := newCommandHandlerTestDB(t)
		defer cleanup()

		expectReviewLock(mock, true)
		mock.ExpectQuery(`SELECT id,name,data_type,output_type,.*FROM score_configs WHERE tenant_id=\$1 AND id=ANY`).
			WithArgs("tenant-1", sqlmock.AnyArg(), false).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "data_type", "output_type", "min", "max", "categories", "choice_scores", "scorer_type", "scorer_language", "has_code", "has_judge", "has_dag"}).AddRow("sc-1", "Quality", "NUMERIC", "numeric", 0, 1, nil, nil, "manual", "", false, false, false))
		mock.ExpectExec(`INSERT INTO annotation_item_scores`).
			WithArgs(sqlmock.AnyArg(), "item-1", "sc-1", "0.8", "tenant-1", sqlmock.AnyArg(), nil, "", "Quality", "numeric").
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		cmd := NewSubmitAnnotationCommand("tenant-1", "item-1", "user-1",
			[]ScoreEntry{{ScoreConfigID: "sc-1", ScoreID: "0.8"}}, "user-1", "")
		if _, err := handler.handleSubmitAnnotation(context.Background(), cmd); err != nil {
			t.Fatalf("submit: %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("unmet sql expectations: %v", err)
		}
	})

	t.Run("foreign score config is NotFound", func(t *testing.T) {
		handler, mock, cleanup := newCommandHandlerTestDB(t)
		defer cleanup()

		expectReviewLock(mock, true)
		mock.ExpectQuery(`SELECT id,name,data_type,output_type,.*FROM score_configs WHERE tenant_id=\$1 AND id=ANY`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "data_type", "output_type", "min", "max", "categories", "choice_scores", "scorer_type", "scorer_language", "has_code", "has_judge", "has_dag"}))
		mock.ExpectRollback()

		cmd := NewSubmitAnnotationCommand("tenant-1", "item-1", "user-1",
			[]ScoreEntry{{ScoreConfigID: "other-tenant-sc", ScoreID: "1"}}, "user-1", "")
		_, err := handler.handleSubmitAnnotation(context.Background(), cmd)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v, want ErrNotFound", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("unmet sql expectations: %v", err)
		}
	})
}

// Queue update, delete and item adds verify the queue belongs to the
// caller's tenant before emitting an event.
func TestQueueCommandsRejectForeignQueue(t *testing.T) {
	cmds := []interface{ GetID() string }{
		NewUpdateQueueCommand("q-other", "tenant-1", "user-1", ""),
		NewDeleteQueueCommand("q-other", "tenant-1", "user-1", ""),
		NewAddItemToQueueCommand("tenant-1", "q-other", "trace-1", "", 0, "user-1", ""),
	}
	for _, c := range cmds {
		handler, mock, cleanup := newCommandHandlerTestDB(t)
		mock.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM annotation_queues WHERE id = \$1 AND tenant_id = \$2\)`).
			WithArgs("q-other", "tenant-1").
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
		events, err := handler.Handle(context.Background(), c.(commands.Command))
		if !errors.Is(err, ErrNotFound) || len(events) != 0 {
			t.Fatalf("%T: events=%d err=%v, want ErrNotFound and no events", c, len(events), err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("%T: unmet sql expectations: %v", c, err)
		}
		cleanup()
	}
}
