package sandbox

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestWarmInstanceCacheNormalizesStoppedLifecycleDrift(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer db.Close()

	columns := []string{
		"id", "session_id", "instance_id", "container_id", "backend", "status", "lifecycle_state",
		"last_used_at", "name", "agent_id", "persistent", "config", "image", "short_code", "agent_target",
	}
	mock.ExpectQuery(`SELECT id, session_id, instance_id, container_id, backend, status, lifecycle_state,\s+last_used_at, name, agent_id, persistent, config, image, short_code, agent_target\s+FROM sandbox_instances`).
		WillReturnRows(sqlmock.NewRows(columns).AddRow(
			"sbx-a", "sess-a", nil, "ctr-a", "kubernetes", "running", "stopped",
			nil, "manual", nil, false, []byte(`{"image":"alpine","tenant_id":"tenant-a","session_id":"sess-a"}`), "alpine", "abc123", nil,
		))

	m := &SandboxManager{
		db:                 sqlx.NewDb(db, "sqlmock"),
		instances:          make(map[string]*Instance),
		instancesBySandbox: make(map[string]*Instance),
	}
	m.warmInstanceCache()

	inst := m.instances["sess-a"]
	if inst == nil {
		t.Fatal("expected warmed instance")
	}
	if inst.LifecycleState != LifecycleStopped {
		t.Fatalf("LifecycleState = %q, want %q", inst.LifecycleState, LifecycleStopped)
	}
	if inst.Status != StatusStopped {
		t.Fatalf("Status = %q, want %q", inst.Status, StatusStopped)
	}
	if inst.LastUsedAt.IsZero() {
		t.Fatal("LastUsedAt should be fail-safe populated when DB value is NULL")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}
