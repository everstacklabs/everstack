package v1

import (
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// Production columns of the tables CreateCron and CreateWebhook touch,
// including the sandbox_id foreign keys.
const cronSandboxPGDDL = `
CREATE TABLE sandbox_instances (
	id varchar(255) PRIMARY KEY,
	session_id varchar(255) NOT NULL,
	tenant_id varchar(255) NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	destroyed_at timestamptz
);
CREATE TABLE sandbox_crons (
	id bigserial PRIMARY KEY,
	tenant_id varchar(255) NOT NULL,
	sandbox_id varchar(255) NOT NULL REFERENCES sandbox_instances(id),
	session_id varchar(255) NOT NULL,
	name varchar(255) NOT NULL,
	schedule varchar(100) NOT NULL,
	command text NOT NULL,
	work_dir varchar(500) DEFAULT '/workspace',
	timeout_seconds int NOT NULL DEFAULT 300,
	enabled boolean NOT NULL DEFAULT true,
	auto_recreate boolean NOT NULL DEFAULT false,
	sandbox_config jsonb DEFAULT '{}',
	created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE sandbox_webhooks (
	id bigserial PRIMARY KEY,
	tenant_id varchar(255) NOT NULL,
	sandbox_id varchar(255) NOT NULL REFERENCES sandbox_instances(id),
	session_id varchar(255) NOT NULL,
	name varchar(255) NOT NULL,
	path varchar(255) NOT NULL UNIQUE,
	secret varchar(255) NOT NULL,
	command text NOT NULL,
	work_dir varchar(500) DEFAULT '/workspace',
	timeout_seconds int NOT NULL DEFAULT 300,
	enabled boolean NOT NULL DEFAULT true,
	rate_limit_rpm int NOT NULL DEFAULT 60,
	auto_recreate boolean NOT NULL DEFAULT false,
	sandbox_config jsonb DEFAULT '{}',
	created_at timestamptz NOT NULL DEFAULT now()
);
`

func newCronSandboxPGServer(t *testing.T) *Server {
	t.Helper()
	db := pgscratch.New(t, "cron_sandbox")
	pgscratch.MustExec(t, db, cronSandboxPGDDL)
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_instances (id, session_id, tenant_id) VALUES
		('sbx_mine', 'mine', '`+ownerTenant+`'),
		('sbx_theirs', 'theirs', '`+otherTenant+`')`)
	m := &sandbox.SandboxManager{}
	m.SetDBForTest(db)
	return &Server{db: db, sandboxMgr: m}
}

// The console sends only the session id. Until 2026-12-06 the server stored
// an empty sandbox_id and the insert failed on the foreign key.
func TestPGCreateCronAndWebhookResolveTheSessionsSandbox(t *testing.T) {
	s := newCronSandboxPGServer(t)
	ctx := sessionPrincipal(ownerTenant)

	cron, err := s.CreateCron(ctx, connect.NewRequest(&agentspb.CreateCronRequest{
		SessionId: "mine", Name: "nightly", Schedule: "0 * * * *", Command: "echo ok",
	}))
	if err != nil {
		t.Fatalf("CreateCron with only a session id: %v", err)
	}
	if got := cron.Msg.GetCron().GetSandboxId(); got != "sbx_mine" {
		t.Fatalf("cron sandbox_id = %q, want sbx_mine", got)
	}

	hook, err := s.CreateWebhook(ctx, connect.NewRequest(&agentspb.CreateWebhookRequest{
		SessionId: "mine", Name: "deploy", Command: "echo ok",
	}))
	if err != nil {
		t.Fatalf("CreateWebhook with only a session id: %v", err)
	}
	if got := hook.Msg.GetWebhook().GetSandboxId(); got != "sbx_mine" {
		t.Fatalf("webhook sandbox_id = %q, want sbx_mine", got)
	}
}

// A job may not be stored against another tenant's sandbox: warm-on-boot and
// the idle reaper find a sandbox's jobs by sandbox_id.
func TestPGCreateCronRefusesAForeignOrMismatchedSandboxID(t *testing.T) {
	s := newCronSandboxPGServer(t)
	ctx := sessionPrincipal(ownerTenant)

	for _, tc := range []struct{ name, session, sandboxID string }{
		{"another tenant's sandbox id", "mine", "sbx_theirs"},
		{"another tenant's session", "theirs", ""},
		{"a session with no sandbox", "nothing-here", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.CreateCron(ctx, connect.NewRequest(&agentspb.CreateCronRequest{
				SessionId: tc.session, SandboxId: tc.sandboxID,
				Name: "x", Schedule: "0 * * * *", Command: "echo ok",
			}))
			if err == nil {
				t.Fatal("CreateCron succeeded")
			}
			if code := connect.CodeOf(err); code == connect.CodeInternal {
				t.Fatalf("want a client error, got %v", err)
			}
		})
	}

	var n int
	if err := s.sandboxMgr.DB().Get(&n, `SELECT count(*) FROM sandbox_crons`); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d cron rows written by refused calls", n)
	}
}
