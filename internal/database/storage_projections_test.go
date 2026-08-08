package database

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func storageProjectionEvent(t *testing.T, eventType string, payload map[string]interface{}) Event {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return Event{Type: eventType, Payload: data}
}

func storageProjectionManager(t *testing.T) (*ProjectionManager, sqlmock.Sqlmock) {
	t.Helper()
	rawDB, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New(): %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })
	return NewProjectionManager(sqlx.NewDb(rawDB, "sqlmock"), nil), mock
}

func TestStorageConfigProjectionsRejectMissingTenant(t *testing.T) {
	pm := NewProjectionManager(nil, nil)
	events := []struct {
		name string
		run  func(context.Context, Event) error
	}{
		{name: "create", run: pm.handleStorageConfigCreated},
		{name: "update", run: pm.handleStorageConfigUpdated},
		{name: "delete", run: pm.handleStorageConfigDeleted},
	}

	for _, tt := range events {
		t.Run(tt.name, func(t *testing.T) {
			event := storageProjectionEvent(t, "storage_config."+tt.name, map[string]interface{}{"id": "config-1"})
			if err := tt.run(context.Background(), event); err == nil {
				t.Fatal("projection error = nil, want missing tenant error")
			}
		})
	}
}

func TestStorageConfigCreatedCannotOverwriteAnotherTenant(t *testing.T) {
	pm, mock := storageProjectionManager(t)
	mock.ExpectExec(`ON CONFLICT \(id\) DO UPDATE SET[\s\S]*WHERE object_storage_configs\.tenant_id = EXCLUDED\.tenant_id`).
		WillReturnResult(sqlmock.NewResult(0, 0))

	event := storageProjectionEvent(t, "storage_config.created", map[string]interface{}{
		"id": "config-1", "tenant_id": "tenant-2", "provider": "s3", "bucket": "bucket",
		"created_at": "2026-08-07T00:00:00Z", "updated_at": "2026-08-07T00:00:00Z",
	})
	if err := pm.handleStorageConfigCreated(context.Background(), event); err == nil {
		t.Fatal("projection error = nil, want tenant conflict error")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestStorageConfigUpdatedScopesAndVerifiesTenant(t *testing.T) {
	pm, mock := storageProjectionManager(t)
	query := regexp.QuoteMeta("UPDATE object_storage_configs SET updated_at = $2::timestamptz WHERE id = $1 AND tenant_id = $3")
	mock.ExpectExec(query).
		WithArgs("config-1", "2026-08-07T00:00:00Z", "tenant-2").
		WillReturnResult(sqlmock.NewResult(0, 0))

	event := storageProjectionEvent(t, "storage_config.updated", map[string]interface{}{
		"id": "config-1", "tenant_id": "tenant-2", "updated_at": "2026-08-07T00:00:00Z",
	})
	if err := pm.handleStorageConfigUpdated(context.Background(), event); err == nil {
		t.Fatal("projection error = nil, want tenant mismatch error")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestStorageConfigDeletedVerifiesTenant(t *testing.T) {
	pm, mock := storageProjectionManager(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT tenant_id FROM object_storage_configs WHERE id = $1")).
		WithArgs("config-1").
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id"}).AddRow("tenant-1"))

	event := storageProjectionEvent(t, "storage_config.deleted", map[string]interface{}{
		"id": "config-1", "tenant_id": "tenant-2",
	})
	if err := pm.handleStorageConfigDeleted(context.Background(), event); err == nil {
		t.Fatal("projection error = nil, want tenant mismatch error")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestStorageConfigDeletedReplayIsIdempotentWhenAlreadyAbsent(t *testing.T) {
	pm, mock := storageProjectionManager(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT tenant_id FROM object_storage_configs WHERE id = $1")).
		WithArgs("config-1").
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id"}))

	event := storageProjectionEvent(t, "storage_config.deleted", map[string]interface{}{
		"id": "config-1", "tenant_id": "tenant-2",
	})
	if err := pm.handleStorageConfigDeleted(context.Background(), event); err != nil {
		t.Fatalf("projection error = %v, want idempotent success", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestStorageConfigDeletedRemovesOwnedRow(t *testing.T) {
	pm, mock := storageProjectionManager(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT tenant_id FROM object_storage_configs WHERE id = $1")).
		WithArgs("config-1").
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id"}).AddRow("tenant-2"))
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM object_storage_configs WHERE id = $1 AND tenant_id = $2")).
		WithArgs("config-1", "tenant-2").
		WillReturnResult(sqlmock.NewResult(0, 1))

	event := storageProjectionEvent(t, "storage_config.deleted", map[string]interface{}{
		"id": "config-1", "tenant_id": "tenant-2",
	})
	if err := pm.handleStorageConfigDeleted(context.Background(), event); err != nil {
		t.Fatalf("projection error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
