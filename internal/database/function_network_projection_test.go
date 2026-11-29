package database

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

type functionArrayConverter struct{}

func (functionArrayConverter) ConvertValue(value interface{}) (driver.Value, error) {
	if values, ok := value.([]string); ok {
		return strings.Join(values, ","), nil
	}
	return driver.DefaultParameterConverter.ConvertValue(value)
}

func TestFunctionProjectionsPersistNetworkPolicy(t *testing.T) {
	raw, mock, err := sqlmock.New(sqlmock.ValueConverterOption(functionArrayConverter{}))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	manager := NewProjectionManager(sqlx.NewDb(raw, "sqlmock"), nil)
	payload := map[string]interface{}{
		"id": "function-a", "tenant_id": "tenant-a", "name": "fn", "description": "", "mode": "isolated",
		"parameters": map[string]interface{}{}, "timeout_ms": 3000, "memory_mb": 512, "max_retries": 0, "enabled": true,
		"created_at": "2026-11-13T12:00:00Z", "updated_at": "2026-11-13T12:00:00Z",
		"isolated": map[string]interface{}{"runtime": "python3", "code": "pass", "packages": []interface{}{"requests"}, "network_mode": "whitelist", "allowed_hosts": []interface{}{"pypi.org"}},
	}
	data, _ := json.Marshal(payload)
	mock.ExpectExec(`(?s)INSERT INTO functions .*network_mode, allowed_hosts.*network_mode=EXCLUDED.network_mode, allowed_hosts=EXCLUDED.allowed_hosts`).WillReturnResult(sqlmock.NewResult(1, 1))
	if err := manager.handleFunctionCreated(context.Background(), Event{Payload: data}); err != nil {
		t.Fatal(err)
	}

	update, _ := json.Marshal(map[string]interface{}{
		"id": "function-a", "tenant_id": "tenant-a", "updated_at": "2026-11-13T12:01:00Z",
		"isolated": map[string]interface{}{"network_mode": "allow", "allowed_hosts": []interface{}{}},
	})
	mock.ExpectExec(`(?s)UPDATE functions SET .*network_mode = .*allowed_hosts = .*WHERE id = .*tenant_id =`).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := manager.handleFunctionUpdated(context.Background(), Event{Payload: update}); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestFunctionUpdateProjectionPreservesOmittedNetworkPolicy(t *testing.T) {
	raw, mock, err := sqlmock.New(sqlmock.ValueConverterOption(functionArrayConverter{}))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	manager := NewProjectionManager(sqlx.NewDb(raw, "sqlmock"), nil)
	update, _ := json.Marshal(map[string]interface{}{
		"id": "function-a", "tenant_id": "tenant-a", "updated_at": "2026-11-13T12:01:00Z",
		"isolated": map[string]interface{}{"runtime": "python3", "code": "pass", "packages": []interface{}{"requests"}},
	})
	mock.ExpectExec(`(?s)UPDATE functions SET updated_at = .*runtime = .*code = .*packages = .*WHERE id = .*tenant_id =`).
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := manager.handleFunctionUpdated(context.Background(), Event{Payload: update}); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
