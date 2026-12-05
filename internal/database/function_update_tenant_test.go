package database

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

// The update projection must filter on the owning tenant, not the id alone.
func TestFunctionUpdatedProjectionIsTenantScoped(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	pm := NewProjectionManager(sqlx.NewDb(raw, "sqlmock"), NewInMemoryEventBus())

	mock.ExpectExec(regexp.QuoteMeta("UPDATE functions SET updated_at = $2::timestamptz, name = $3 WHERE id = $1 AND tenant_id = $4")).
		WithArgs("fn-1", "2026-11-12T00:00:00Z", "renamed", "tenant-a").
		WillReturnResult(sqlmock.NewResult(0, 1))

	err = pm.handleFunctionUpdated(context.Background(), Event{Payload: []byte(
		`{"id":"fn-1","tenant_id":"tenant-a","updated_at":"2026-11-12T00:00:00Z","name":"renamed"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestFunctionUpdatedProjectionRefusesMissingTenant(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	pm := NewProjectionManager(sqlx.NewDb(raw, "sqlmock"), NewInMemoryEventBus())

	err = pm.handleFunctionUpdated(context.Background(), Event{Payload: []byte(
		`{"id":"fn-1","updated_at":"2026-11-12T00:00:00Z","name":"renamed"}`)})
	if err == nil {
		t.Fatal("update without a tenant was accepted")
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
