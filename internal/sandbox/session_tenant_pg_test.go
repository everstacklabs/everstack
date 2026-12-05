package sandbox

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
)

// The production columns the cron/webhook ownership checks read.
const triggersPGDDL = `
CREATE TABLE sandbox_instances (
	id varchar(255) PRIMARY KEY,
	session_id varchar(255) NOT NULL,
	tenant_id varchar(255) NOT NULL,
	lifecycle_state varchar(50) NOT NULL DEFAULT 'running',
	agent_id varchar(255),
	config jsonb NOT NULL DEFAULT '{}'
);
CREATE TABLE sandbox_crons (
	id bigserial PRIMARY KEY,
	tenant_id varchar(255) NOT NULL,
	sandbox_id varchar(255) NOT NULL REFERENCES sandbox_instances(id),
	session_id varchar(255) NOT NULL,
	enabled boolean NOT NULL DEFAULT true,
	auto_recreate boolean NOT NULL DEFAULT false
);
CREATE TABLE sandbox_webhooks (
	id bigserial PRIMARY KEY,
	tenant_id varchar(255) NOT NULL,
	sandbox_id varchar(255) NOT NULL REFERENCES sandbox_instances(id),
	session_id varchar(255) NOT NULL,
	enabled boolean NOT NULL DEFAULT true,
	auto_recreate boolean NOT NULL DEFAULT false
);
INSERT INTO sandbox_instances (id, session_id, tenant_id) VALUES
	('sbx_b', 'sess-b', 'tenant-b'),
	('sbx_a', 'sess-a', 'tenant-a');
`

func TestPGSessionUsableByTenant(t *testing.T) {
	db := pgscratch.New(t, "session_tenant")
	pgscratch.MustExec(t, db, triggersPGDDL)
	m := &SandboxManager{db: db}
	ctx := context.Background()

	cases := []struct {
		name, session, tenant string
		live                  *Instance
		refused               bool
	}{
		{name: "another tenant's row", session: "sess-b", tenant: "tenant-a", refused: true},
		{name: "own row", session: "sess-b", tenant: "tenant-b"},
		{name: "unknown session (created on first run)", session: "sess-new", tenant: "tenant-a"},
		{name: "tenantless live instance, DB says another tenant", session: "sess-b", tenant: "tenant-a",
			live: &Instance{ID: "sbx_b"}, refused: true},
		{name: "tenantless live instance, DB says the caller", session: "sess-b", tenant: "tenant-b",
			live: &Instance{ID: "sbx_b"}},
		{name: "tenantless live instance with no row proves nothing", session: "sess-ghost", tenant: "tenant-a",
			live: &Instance{ID: "sbx_ghost"}, refused: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sessions := map[string]*Instance{}
			if c.live != nil {
				sessions[c.session] = c.live
			}
			m.SeedSessionsForTest(sessions)
			err := m.SessionUsableByTenant(ctx, c.session, c.tenant)
			if c.refused != errors.Is(err, ErrSessionOwnedElsewhere) {
				t.Fatalf("SessionUsableByTenant = %v, refused want %v", err, c.refused)
			}
		})
	}

	// A failed lookup refuses rather than allowing.
	m.SeedSessionsForTest(map[string]*Instance{})
	closed := pgscratch.New(t, "session_tenant_closed")
	closed.Close()
	broken := &SandboxManager{db: closed}
	broken.SeedSessionsForTest(map[string]*Instance{})
	if err := broken.SessionUsableByTenant(ctx, "sess-a", "tenant-a"); !errors.Is(err, ErrSessionOwnedElsewhere) {
		t.Fatalf("lookup error must refuse, got %v", err)
	}
}

// A job row stores the sandbox_id its creator sent. Another tenant's job
// naming this sandbox must not keep it alive past its idle window.
func TestPGTriggersOnlyCountTheSandboxTenantsJobs(t *testing.T) {
	db := pgscratch.New(t, "trigger_tenant")
	pgscratch.MustExec(t, db, triggersPGDDL)
	m := &SandboxManager{db: db}

	pgscratch.MustExec(t, db, `
		INSERT INTO sandbox_crons (tenant_id, sandbox_id, session_id, auto_recreate) VALUES ('tenant-a', 'sbx_b', 'sess-a', true);
		INSERT INTO sandbox_webhooks (tenant_id, sandbox_id, session_id, auto_recreate) VALUES ('tenant-a', 'sbx_b', 'sess-a', true);`)
	if m.hasActiveTriggers("sbx_b") {
		t.Fatal("tenant-a's jobs kept tenant-b's sandbox alive")
	}

	pgscratch.MustExec(t, db, `
		INSERT INTO sandbox_webhooks (tenant_id, sandbox_id, session_id, auto_recreate) VALUES ('tenant-b', 'sbx_b', 'sess-b', true);`)
	if !m.hasActiveTriggers("sbx_b") {
		t.Fatal("the sandbox's own webhook must keep it alive")
	}
}
