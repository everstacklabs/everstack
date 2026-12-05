package database

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

// The update projection must filter on the owning tenant, not the id alone.
func TestWorkflowUpdatedProjectionIsTenantScoped(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	pm := NewProjectionManager(sqlx.NewDb(raw, "sqlmock"), NewInMemoryEventBus())

	mock.ExpectExec(regexp.QuoteMeta("UPDATE workflows SET updated_at = $2::timestamptz, version = version + 1, name = $3 WHERE id = $1 AND tenant_id = $4")).
		WithArgs("wf-1", "2026-12-02T00:00:00Z", "renamed", "tenant-a").
		WillReturnResult(sqlmock.NewResult(0, 1))

	err = pm.handleWorkflowUpdated(context.Background(), Event{Payload: []byte(
		`{"id":"wf-1","tenant_id":"tenant-a","updated_at":"2026-12-02T00:00:00Z","name":"renamed"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowUpdatedProjectionRefusesMissingTenant(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	pm := NewProjectionManager(sqlx.NewDb(raw, "sqlmock"), NewInMemoryEventBus())

	err = pm.handleWorkflowUpdated(context.Background(), Event{Payload: []byte(
		`{"id":"wf-1","updated_at":"2026-12-02T00:00:00Z","name":"renamed"}`)})
	if err == nil {
		t.Fatal("update without a tenant was accepted")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// A create event whose id collides with another tenant's workflow must not
// overwrite that workflow.
func TestWorkflowCreatedUpsertIsTenantScoped(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	pm := NewProjectionManager(sqlx.NewDb(raw, "sqlmock"), NewInMemoryEventBus())

	mock.ExpectExec(`(?s)INSERT INTO workflows.*ON CONFLICT \(id\) DO UPDATE SET.*WHERE workflows\.tenant_id = EXCLUDED\.tenant_id`).
		WillReturnResult(sqlmock.NewResult(0, 1))

	err = pm.handleWorkflowCreated(context.Background(), Event{Payload: []byte(
		`{"id":"wf-1","tenant_id":"tenant-a","name":"n","description":"","nodes":[],"edges":[],"viewport":{},"enabled":false,"version":1,"created_at":"2026-12-02T00:00:00Z","updated_at":"2026-12-02T00:00:00Z"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
