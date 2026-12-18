package sandbox

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

type recoveredShellBackend struct {
	Backend
	openedID string
	conn     recoveredShellConn
}

type recoveredShellConn struct{ bytes.Buffer }

func (*recoveredShellConn) Close() error    { return nil }
func (*recoveredShellBackend) Name() string { return "test" }
func (b *recoveredShellBackend) Shell(_ context.Context, id string, _ []string) (*ShellSession, error) {
	b.openedID = id
	return &ShellSession{Conn: &b.conn}, nil
}

func TestShellBySandboxIDRecoversPersistedInstance(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	backend := &recoveredShellBackend{}
	m := &SandboxManager{db: sqlx.NewDb(raw, "sqlmock"), backend: backend}
	const id = "sbx-created-by-another-gateway"
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT config, image, tenant_id, session_id FROM sandbox_instances WHERE id = $1`)).WithArgs(id).
		WillReturnRows(sqlmock.NewRows([]string{"config", "image", "tenant_id", "session_id"}).AddRow([]byte(`{"session_id":"session-a","tenant_id":"tenant-a"}`), "alpine", "tenant-a", "session-a"))
	mock.ExpectQuery(`SELECT container_id, backend, status, lifecycle_state, created_at, billing_started_at, billing_ended_at, billing_terms, name, agent_id, persistent, instance_id, destroyed_at`).WithArgs(id).
		WillReturnRows(sqlmock.NewRows([]string{"container_id", "backend", "status", "lifecycle_state", "created_at", "billing_started_at", "billing_ended_at", "name", "agent_id", "persistent", "instance_id", "destroyed_at"}).
			AddRow("vm-a", "test", "running", "running", time.Now(), nil, nil, "sandbox-a", nil, false, "instance-a", nil))
	expectTouch := func() {
		mock.ExpectExec(`UPDATE sandbox_instances\s+SET last_used_at = NOW\(\)`).WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	waitForWrites := func() {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			err := mock.ExpectationsWereMet()
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
		}
	}
	expectTouch()
	sess, err := m.ShellBySandboxID(context.Background(), id, []string{"/bin/sh"}, "")
	if err != nil {
		t.Fatalf("persisted SSH sandbox was unreachable: %v", err)
	}
	defer sess.Conn.Close()
	if backend.openedID != id {
		t.Fatalf("opened sandbox %q, want exact authenticated id %q", backend.openedID, id)
	}
	waitForWrites()
	// Input on the standalone proxy must keep the sandbox alive even though
	// the session has never been in this process's in-memory registry.
	m.lastTouchWrite.Delete("id:" + id)
	expectTouch()
	if _, err := io.WriteString(sess.Conn, "echo hello\n"); err != nil {
		t.Fatal(err)
	}
	waitForWrites()
}

func TestShellBySandboxIDDoesNotOpenMissingPersistedInstance(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	backend := &recoveredShellBackend{}
	m := &SandboxManager{db: sqlx.NewDb(raw, "sqlmock"), backend: backend}
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT config, image, tenant_id, session_id FROM sandbox_instances WHERE id = $1`)).WithArgs("missing-id").WillReturnError(sql.ErrNoRows)
	if _, err := m.ShellBySandboxID(context.Background(), "missing-id", nil, ""); err == nil {
		t.Fatal("missing sandbox opened")
	}
	if backend.openedID != "" {
		t.Fatal("backend called for missing sandbox")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestShellBySandboxIDKeepsInMemoryBackendSupport(t *testing.T) {
	backend := &recoveredShellBackend{}
	inst := &Instance{ID: "local-sandbox", Config: InstanceConfig{SessionID: "local-session"}}
	m := &SandboxManager{backend: backend, instancesBySandbox: map[string]*Instance{inst.ID: inst}}
	sess, err := m.ShellBySandboxID(context.Background(), inst.ID, []string{"/bin/sh"}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Conn.Close()
	if backend.openedID != inst.ID {
		t.Fatal("in-memory sandbox did not open without a database")
	}
}

// The console always sends the shell-session id it minted for its tab. A
// backend without persistent sessions (Docker) must open a fresh shell for it
// instead of refusing, and must not claim the session was resumed.
func TestOpenShellIgnoresSessionIDOnNonPersistentBackend(t *testing.T) {
	backend := &recoveredShellBackend{}
	m := &SandboxManager{backend: backend}
	sess, err := m.openShell(context.Background(), "sbx_1", "client-minted-id", []string{"/bin/sh"})
	if err != nil {
		t.Fatalf("openShell: %v", err)
	}
	if backend.openedID != "sbx_1" {
		t.Fatalf("backend opened %q, want sbx_1", backend.openedID)
	}
	if sess.ShellSessionID != "" {
		t.Fatalf("ShellSessionID = %q, want empty (no resume on this backend)", sess.ShellSessionID)
	}
}
