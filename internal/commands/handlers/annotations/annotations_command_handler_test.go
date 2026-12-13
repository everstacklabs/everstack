package annotations

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/jmoiron/sqlx"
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

			mock.ExpectBegin()
			mock.ExpectExec(`(?s)UPDATE annotation_queue_items.*tenant_id = \$6.*\(assigned_to = \$5 OR assigned_to = ''\).*ANY\(annotation_queues\.annotators\)`).
				WithArgs("item-1", "user-1", sqlmock.AnyArg(), sqlmock.AnyArg(), "user-1", "tenant-1").
				WillReturnResult(sqlmock.NewResult(0, tt.rows))
			if tt.wantErr {
				mock.ExpectRollback()
			} else {
				mock.ExpectExec(`DELETE FROM annotation_item_scores WHERE queue_item_id = \$1 AND tenant_id = \$2`).
					WithArgs("item-1", "tenant-1").
					WillReturnResult(sqlmock.NewResult(0, 0))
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

			mock.ExpectExec(`(?s)UPDATE annotation_queue_items.*tenant_id = \$5.*\(assigned_to = \$4 OR assigned_to = ''\).*ANY\(annotation_queues\.annotators\)`).
				WithArgs("item-1", sqlmock.AnyArg(), sqlmock.AnyArg(), "user-1", "tenant-1").
				WillReturnResult(sqlmock.NewResult(0, tt.rows))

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

		mock.ExpectBegin()
		mock.ExpectExec(`(?s)UPDATE annotation_queue_items`).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM score_configs WHERE tenant_id = \$1 AND id = ANY`).
			WithArgs("tenant-1", sqlmock.AnyArg()).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectExec(`DELETE FROM annotation_item_scores`).WithArgs("item-1", "tenant-1").
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectExec(`(?s)INSERT INTO annotation_item_scores`).
			WithArgs(sqlmock.AnyArg(), "item-1", "sc-1", "0.8", "tenant-1", sqlmock.AnyArg()).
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

		mock.ExpectBegin()
		mock.ExpectExec(`(?s)UPDATE annotation_queue_items`).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM score_configs`).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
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
