package annotations

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestGetNextItemHandlerFiltersAndClaimsAssignableItems(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	xdb := sqlx.NewDb(db, "sqlmock")
	defer func() {
		_ = xdb.Close()
	}()

	columns := []string{
		"id", "queue_id", "tenant_id", "trace_id", "observation_id",
		"assigned_to", "assigned_at", "status", "priority",
		"completed_by", "completed_at", "created_at", "updated_at",
	}
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs("review:tenant-1:queue-1:user-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`(?s)WITH candidate AS .*i.tenant_id=\$2.*q.status='active'.*i.status='in_progress'.*i.status='pending'.*i.assigned_to='' OR i.assigned_to=\$3.*i.priority DESC.*FOR UPDATE OF i SKIP LOCKED.*UPDATE annotation_queue_items SET assigned_to=\$3.*tenant_id=\$2.*RETURNING`).
		WithArgs("queue-1", "tenant-1", "user-1").
		WillReturnRows(sqlmock.NewRows(columns).AddRow("item-1", "queue-1", "tenant-1", "trace-1", "", "user-1", nil, "in_progress", 10, "", nil, "2026-07-07T10:00:00Z", "2026-07-07T10:00:00Z"))
	mock.ExpectCommit()

	handler := NewGetNextItemHandler(xdb)
	got, err := handler.Handle(context.Background(), NewGetNextItemQuery("tenant-1", "queue-1", "user-1"))
	if err != nil {
		t.Fatalf("Handle() error = %v, want nil", err)
	}
	item, ok := got.(*QueueItemReadModel)
	if !ok {
		t.Fatalf("Handle() returned %T, want *QueueItemReadModel", got)
	}
	if item.ID != "item-1" {
		t.Fatalf("item ID = %q, want item-1", item.ID)
	}
	if !item.AssignedTo.Valid || item.AssignedTo.String != "user-1" {
		t.Fatalf("assigned_to = %#v, want user-1", item.AssignedTo)
	}
	if item.Status != "in_progress" {
		t.Fatalf("status = %q, want in_progress", item.Status)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}
