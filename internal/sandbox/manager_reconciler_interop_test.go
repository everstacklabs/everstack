package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jmoiron/sqlx"
)

func TestDirectCreateLifecycleStateAvoidsReconcilerClaims(t *testing.T) {
	rawDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sqlmock: %v", err)
	}
	defer rawDB.Close()

	manager := &SandboxManager{db: sqlx.NewDb(rawDB, "sqlmock")}

	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")
	if got := manager.directCreateLifecycleState(); got != "provisioning" {
		t.Fatalf("reconciler-enabled state = %q, want provisioning", got)
	}

	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "false")
	if got := manager.directCreateLifecycleState(); got != "pending" {
		t.Fatalf("legacy state = %q, want pending", got)
	}
}

func TestMarkDestroyedMakesDirectCleanupTerminalForReconciler(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sqlmock: %v", err)
	}
	defer rawDB.Close()
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")

	manager := &SandboxManager{db: sqlx.NewDb(rawDB, "sqlmock")}
	mock.ExpectExec(`UPDATE sandbox_instances[\s\S]*desired_state='terminated'[\s\S]*lifecycle_state=CASE[\s\S]*workspace_run_id=[$]5[\s\S]*billing_started_at IS NULL`).
		WithArgs(true, nil, "manual", "sbx-test", "run-1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	manager.finishDirectCleanup("sbx-test", "run-1", nil, "manual")

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}

type remoteAbsenceProbe struct {
	*workspaceFakeBackend
	expectedID, expectedOwner, expectedNode string
	absent                                  bool
}

func (r *remoteAbsenceProbe) RemoteSandboxMissing(_ context.Context, id, owner, node string) bool {
	return r.absent && id == r.expectedID && owner == r.expectedOwner && node == r.expectedNode
}

func TestConfirmRemoteAbsenceUsesRecordedPlacement(t *testing.T) {
	backend := &remoteAbsenceProbe{workspaceFakeBackend: &workspaceFakeBackend{guestGone: true},
		expectedID: "sbx-1", expectedOwner: "node:9090", expectedNode: "node-a"}
	m := newWorkspaceTestManager(t, backend)
	if m.backendConfirmsAbsent(t.Context(), "sbx-1") {
		t.Fatal("absence inferred without owner")
	}
	mock := withSQLN(t, m, "", "", 0)
	for _, tc := range []struct {
		absent bool
		node   string
		want   bool
	}{
		{false, "node-a", false}, {true, "node-b", false}, {true, "node-a", true},
	} {
		backend.absent = tc.absent
		mock.ExpectQuery(`SELECT COALESCE\(agent_target`).WithArgs("sbx-1").WillReturnRows(sqlmock.NewRows([]string{"owner", "node"}).AddRow("node:9090", tc.node))
		if got := m.backendConfirmsAbsent(t.Context(), "sbx-1"); got != tc.want {
			t.Fatalf("absent=%t node=%s, got %t", tc.absent, tc.node, got)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPGLegacyReviveRequiresPromisedSave(t *testing.T) {
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "false")
	db := pgscratch.New(t, "legacy_revive")
	ddl, err := os.ReadFile("../orchestrator/sandbox/testdata/sandbox_instances.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, string(ddl))
	backend := &workspaceFakeBackend{log: &callLog{}}
	m := newWorkspaceTestManager(t, backend)
	m.db = db
	m.SetTenantTierResolver(func(string) string { return "enterprise" })
	cfg, _ := json.Marshal(InstanceConfig{TenantID: "tenant-a", SessionID: "sess-1"})
	missing := t.TempDir() + "/missing.tar.gz"
	_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,config,status,lifecycle_state,desired_state,workspace_snapshot_ref)
 VALUES('sbx-1','sess-1','tenant-a','docker','test',$1,'stopped','stopped','stopped',$2)`, cfg, missing)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.ReviveSandbox(t.Context(), "sbx-1")
	if !errors.Is(err, ErrWorkspaceRestoreFailed) || backend.created != 0 {
		t.Fatalf("missing save: err=%v created=%d", err, backend.created)
	}
	var state, status, ref string
	if err := db.QueryRow(`SELECT lifecycle_state,status,workspace_snapshot_ref FROM sandbox_instances WHERE id='sbx-1'`).Scan(&state, &status, &ref); err != nil || state != "stopped" || status != "stopped" || ref != missing {
		t.Fatalf("row after refusal: %q %q %q %v", state, status, ref, err)
	}
}

func TestPGDirectDestroyReleasesOnlyConfirmedSlots(t *testing.T) {
	db := pgscratch.New(t, "sandbox_slot")
	ddl, err := os.ReadFile("../orchestrator/sandbox/testdata/sandbox_instances.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, string(ddl))
	manager := &SandboxManager{db: db}
	const seed = `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,status,lifecycle_state,desired_state)
		VALUES ($1,$1,'owner','docker','test','running','running','running')`
	for _, mode := range []string{"false", "true"} {
		t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", mode)
		if _, err := db.Exec(seed, mode); err != nil {
			t.Fatal(err)
		}
		var runID string
		if err := db.Get(&runID, "SELECT workspace_run_id FROM sandbox_instances WHERE id=$1", mode); err != nil {
			t.Fatal(err)
		}
		if err := manager.finishDirectCleanup(mode, runID, errors.New("not confirmed"), "manual"); err != nil {
			t.Fatal(err)
		}
		if n, err := manager.ConcurrentSandboxCount(t.Context(), "owner", ""); err != nil || n != 1 {
			t.Fatalf("mode %s: lost unconfirmed machine, slots=%d err=%v", mode, n, err)
		}
		if err := manager.finishDirectCleanup(mode, runID, nil, "manual"); err != nil {
			t.Fatal(err)
		}
		if n, err := manager.ConcurrentSandboxCount(t.Context(), "owner", ""); err != nil || n != 0 {
			t.Fatalf("mode %s: retained destroyed machine, slots=%d err=%v", mode, n, err)
		}
	}
	// Historical direct destroys could retain a running lifecycle. Never
	// ignore a live compute window, even when the status looks terminal.
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET lifecycle_state='running', status='stopped'`,
		`UPDATE sandbox_instances SET billing_started_at=now() WHERE id='true'`)
	if n, err := manager.ConcurrentSandboxCount(t.Context(), "owner", ""); err != nil || n != 1 {
		t.Fatalf("legacy rows: slots=%d err=%v", n, err)
	}
}

func TestMarkDestroyedQueuesFailedCleanupForTermination(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sqlmock: %v", err)
	}
	defer rawDB.Close()
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")

	manager := &SandboxManager{db: sqlx.NewDb(rawDB, "sqlmock")}
	mock.ExpectExec(`UPDATE sandbox_instances[\s\S]*desired_state='terminated'[\s\S]*lifecycle_state=CASE[\s\S]*workspace_run_id=[$]5[\s\S]*billing_started_at IS NULL`).
		WithArgs(false, "backend unavailable", "shutdown", "sbx-test", "run-1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	manager.finishDirectCleanup("sbx-test", "run-1", errors.New("backend unavailable"), "shutdown")

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}

func TestPersistRunningReplacementResetsTerminalDesiredState(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sqlmock: %v", err)
	}
	defer rawDB.Close()

	manager := &SandboxManager{db: sqlx.NewDb(rawDB, "sqlmock")}
	mock.ExpectExec(`ON CONFLICT [(]id[)] DO UPDATE SET[\s\S]*desired_state[\s\S]*THEN 'running'[\s\S]*destroyed_at`).
		WillReturnResult(sqlmock.NewResult(0, 1))

	manager.persistInstance(&Instance{
		ID:             "sbx-test",
		Status:         StatusRunning,
		LifecycleState: LifecycleRunning,
		Backend:        "firecracker-agent",
		CreatedAt:      time.Now().UTC(),
		Config: InstanceConfig{
			SessionID: "session-test",
			TenantID:  "tenant-test",
			Image:     "ghcr.io/everstacklabs/sandbox:node",
		},
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}

func TestShutdownRetainsAgentSandboxes(t *testing.T) {
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	m := &SandboxManager{db: sqlx.NewDb(rawDB, "sqlmock"), backend: namedBackend{name: "firecracker-agent"}}
	classified := &Instance{ID: "known", Config: InstanceConfig{MachineClass: LinuxCPUClass}}
	unclassified := &Instance{ID: "manual"}
	trooper := &Instance{ID: "wks", Persistent: true}
	cleanup, err := m.shutdownInstances(context.Background(), []*Instance{classified, unclassified, trooper})
	if err != nil || len(cleanup) != 0 {
		t.Fatalf("a gateway shutdown must leave agent VMs running, got cleanup %v, %v", cleanup, err)
	}

	// Graceful shutdown with live sandboxes touches neither the backend
	// (the test double would panic on Destroy) nor the database.
	m.instances = map[string]*Instance{"a": classified, "b": unclassified, "c": trooper}
	if err := m.DestroyAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestShutdownStillTearsDownLocalBackends(t *testing.T) {
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")
	rawDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	m := &SandboxManager{db: sqlx.NewDb(rawDB, "sqlmock"), backend: namedBackend{name: "docker"}}
	inst := &Instance{ID: "local"}
	cleanup, err := m.shutdownInstances(context.Background(), []*Instance{inst})
	if err != nil || len(cleanup) != 1 {
		t.Fatalf("local sandboxes die with their process and must still be cleaned up: %v, %v", cleanup, err)
	}
}
