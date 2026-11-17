package ssh

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
)

type resolutionKey struct {
	id       int64
	userID   string
	tenantID string
}

func newResolutionProxy(t *testing.T, keys []resolutionKey, instances map[string]*sandbox.Instance) (*Proxy, sqlmock.Sqlmock) {
	t.Helper()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })
	rows := sqlmock.NewRows([]string{
		"id", "user_id", "tenant_id", "name", "public_key", "fingerprint", "key_type", "last_used_at", "created_at",
	})
	for i, key := range keys {
		rows.AddRow(key.id, key.userID, key.tenantID, "laptop", "ssh-ed25519 AAAA", "SHA256:test", "ssh-ed25519", nil, time.Date(2026, 11, 17, 12, i, 0, 0, time.UTC).Format(time.RFC3339))
	}
	mock.ExpectQuery(`FROM user_ssh_keys`).WillReturnRows(rows)
	mgr := &sandbox.SandboxManager{}
	mgr.SeedInstancesForTest(instances)
	return NewProxy(ProxyConfig{
		KeyStore:       NewKeyStore(sqlx.NewDb(rawDB, "sqlmock")),
		SandboxManager: mgr,
	}), mock
}

func runningSSHInstance(id, tenantID, name, shortCode string) *sandbox.Instance {
	return &sandbox.Instance{
		ID:             id,
		Name:           name,
		ShortCode:      shortCode,
		Status:         sandbox.StatusRunning,
		LifecycleState: sandbox.LifecycleRunning,
		Config:         sandbox.InstanceConfig{TenantID: tenantID},
	}
}

func expectSSHAccess(mock sqlmock.Sqlmock, sandboxID, userID, tenantID string, keyID int64) {
	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM sandbox_ssh_access`).
		WithArgs(sandboxID, userID, tenantID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectExec(`UPDATE user_ssh_keys SET last_used_at`).
		WithArgs(keyID).
		WillReturnResult(sqlmock.NewResult(0, 1))
}

func waitForSSHExpectations(t *testing.T, mock sqlmock.Sqlmock) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		if err := mock.ExpectationsWereMet(); err == nil {
			return
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPublicKeyAuthShortCodeWinsAcrossTenantKeyOrder(t *testing.T) {
	orders := []struct {
		name string
		keys []resolutionKey
	}{
		{name: "name row newer", keys: []resolutionKey{{1, "attacker-user", "tenant-attacker"}, {2, "victim-user", "tenant-victim"}}},
		{name: "short code row newer", keys: []resolutionKey{{2, "victim-user", "tenant-victim"}, {1, "attacker-user", "tenant-attacker"}}},
	}
	for _, test := range orders {
		t.Run(test.name, func(t *testing.T) {
			p, mock := newResolutionProxy(t, test.keys, map[string]*sandbox.Instance{
				"sbx-attacker": runningSSHInstance("sbx-attacker", "tenant-attacker", "v1ct1m", "attacker1"),
				"sbx-victim":   runningSSHInstance("sbx-victim", "tenant-victim", "victim", "v1ct1m"),
			})
			expectSSHAccess(mock, "sbx-victim", "victim-user", "tenant-victim", 2)
			permissions, err := p.publicKeyCallback(fakeConnMeta{user: "v1ct1m"}, testPublicKey(t))
			if err != nil {
				t.Fatal(err)
			}
			if got := permissions.Extensions["sandbox_id"]; got != "sbx-victim" {
				t.Fatalf("sandbox_id = %q, want sbx-victim", got)
			}
			waitForSSHExpectations(t, mock)
		})
	}
}

func TestPublicKeyAuthExactIDWinsOverAnotherTenantName(t *testing.T) {
	p, mock := newResolutionProxy(t, []resolutionKey{
		{1, "attacker-user", "tenant-attacker"},
		{2, "victim-user", "tenant-victim"},
	}, map[string]*sandbox.Instance{
		"sbx-attacker": runningSSHInstance("sbx-attacker", "tenant-attacker", "sbx-victim", "attacker1"),
		"sbx-victim":   runningSSHInstance("sbx-victim", "tenant-victim", "victim", "victim1"),
	})
	expectSSHAccess(mock, "sbx-victim", "victim-user", "tenant-victim", 2)
	permissions, err := p.publicKeyCallback(fakeConnMeta{user: "sbx-victim"}, testPublicKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := permissions.Extensions["sandbox_id"]; got != "sbx-victim" {
		t.Fatalf("sandbox_id = %q, want sbx-victim", got)
	}
	waitForSSHExpectations(t, mock)
}

func TestPublicKeyAuthRefusesAmbiguousSandboxName(t *testing.T) {
	p, mock := newResolutionProxy(t, []resolutionKey{
		{1, "user-a", "tenant-a"},
		{2, "user-b", "tenant-b"},
	}, map[string]*sandbox.Instance{
		"sbx-a": runningSSHInstance("sbx-a", "tenant-a", "shared", "code-a"),
		"sbx-b": runningSSHInstance("sbx-b", "tenant-b", "shared", "code-b"),
	})
	_, err := p.publicKeyCallback(fakeConnMeta{user: "shared"}, testPublicKey(t))
	if err == nil || !strings.Contains(err.Error(), "connect with the sandbox id or short code") {
		t.Fatalf("error = %v, want an id-or-short-code instruction", err)
	}
	if errors.Is(err, errInstancePaused) {
		t.Fatalf("error = %v, want ambiguity refusal", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPublicKeyAuthAllowsUniqueSandboxNameAcrossCandidateTenants(t *testing.T) {
	p, mock := newResolutionProxy(t, []resolutionKey{
		{1, "user-a", "tenant-a"},
		{2, "user-b", "tenant-b"},
	}, map[string]*sandbox.Instance{
		"sbx-a": runningSSHInstance("sbx-a", "tenant-a", "unique", "code-a"),
		"sbx-b": runningSSHInstance("sbx-b", "tenant-b", "other", "code-b"),
	})
	expectSSHAccess(mock, "sbx-a", "user-a", "tenant-a", 1)
	permissions, err := p.publicKeyCallback(fakeConnMeta{user: "unique"}, testPublicKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := permissions.Extensions["sandbox_id"]; got != "sbx-a" {
		t.Fatalf("sandbox_id = %q, want sbx-a", got)
	}
	waitForSSHExpectations(t, mock)
}
