package tools

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
)

func TestPostgresStoreClaimsGrantsAndApprovals(t *testing.T) {
	dsn := os.Getenv("EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("EVS_OPENAI_AGENTS_TEST_POSTGRES_DSN is not set")
	}
	db, err := sqlx.Connect("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := "test_openai_tools_" + regexp.MustCompile(`-`).ReplaceAllString(uuid.NewString(), "")
	if _, err = db.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer db.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
	if _, err = db.Exec(`SET search_path TO ` + schema); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"../../../database/migrations/sql/postgres/openai_agents_api_20260911000000/up.sql",
		"../../../database/migrations/sql/postgres/openai_agent_environment_cleanup_fence_20260911220000/up.sql",
		"../../../database/migrations/sql/postgres/openai_agent_tools_20260911010000/up.sql",
		"../../../database/migrations/sql/postgres/openai_agents_usage_20260911160000/up.sql",
	} {
		migration, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, err = db.Exec(string(migration)); err != nil {
			t.Fatalf("apply production migration %s: %v", path, err)
		}
	}

	ctx := context.Background()
	owner := Owner{OrganizationID: uuid.NewString(), InstanceID: uuid.NewString(), PrincipalID: "user"}
	sid := uuid.NewString()
	connectionID := uuid.NewString()
	if _, err = db.Exec(`INSERT INTO openai_agent_connections
 (id,organization_id,instance_id,name,provider,credential_ref)
 VALUES ($1,$2,$3,'test','openai_agents','encrypted-test-fixture')`, connectionID, owner.OrganizationID, owner.InstanceID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO openai_agent_sessions
 (id,organization_id,instance_id,provider,connection_id,model,environment_type,status,readiness,cleanup_status,idempotency_key,request_fingerprint,created_by)
 VALUES ($1,$2,$3,'openai_agents',$4,'test-model','none','running','pending','active',$5,'fingerprint',$6)`, sid, owner.OrganizationID, owner.InstanceID, connectionID, uuid.NewString(), owner.PrincipalID); err != nil {
		t.Fatal(err)
	}
	store, _ := NewPostgresStore(db, time.Minute)
	grant := Grant{Kind: "function", ResourceID: "fn", Name: "run", UpstreamName: "function__run"}
	if err = store.BindSession(ctx, owner, sid, []Grant{grant}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.GrantForCall(ctx, owner, sid, grant.UpstreamName); err != nil {
		t.Fatal(err)
	}
	foreign := owner
	foreign.InstanceID = uuid.NewString()
	if _, err = store.GrantForCall(ctx, foreign, sid, grant.UpstreamName); err == nil {
		t.Fatal("foreign owner read grant")
	}
	in := Invocation{Owner: owner, SessionID: sid, TurnID: "turn", CallID: "call", Name: grant.UpstreamName}
	if prior, acquired, err := store.BeginCall(ctx, owner, in); err != nil || !acquired || prior != nil {
		t.Fatalf("first claim prior=%v acquired=%v err=%v", prior, acquired, err)
	}
	if prior, acquired, err := store.BeginCall(ctx, owner, in); err != nil || acquired || prior != nil {
		t.Fatalf("duplicate claim prior=%v acquired=%v err=%v", prior, acquired, err)
	}
	want := Result{TurnID: "turn", CallID: "call", Success: true, Output: `{"ok":true}`, State: "completed"}
	if err = store.CompleteCall(ctx, owner, in, want); err != nil {
		t.Fatal(err)
	}
	prior, acquired, err := store.BeginCall(ctx, owner, in)
	if err != nil || acquired || prior == nil || prior.Output != want.Output {
		t.Fatalf("saved result=%v acquired=%v err=%v", prior, acquired, err)
	}

	gate, _ := NewPostgresApprovalGate(db, time.Minute)
	approvalIn := Invocation{Owner: owner, SessionID: sid, TurnID: "turn2", CallID: "call2", Name: "sensitive", Arguments: json.RawMessage(`{"x":1}`)}
	if decision, err := gate.Check(ctx, owner, grant, approvalIn); err != nil || decision != Pending {
		t.Fatalf("decision=%s err=%v", decision, err)
	}
	reviews, err := gate.ListPending(ctx, owner)
	if err != nil || len(reviews) != 1 {
		t.Fatalf("reviews=%v err=%v", reviews, err)
	}
	if err = gate.Resolve(ctx, owner, reviews[0].ID, Approved); err != nil {
		t.Fatal(err)
	}
	if decision, err := gate.Check(ctx, owner, grant, approvalIn); err != nil || decision != Approved {
		t.Fatalf("decision=%s err=%v", decision, err)
	}
}
