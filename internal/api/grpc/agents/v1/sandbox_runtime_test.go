package v1

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	"github.com/everstacklabs/everstack/internal/sandbox"
	sandboxcp "github.com/everstacklabs/everstack/internal/sandbox/controlplane"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/jmoiron/sqlx"
)

func TestSandboxRuntimeStateOnEveryReadPath(t *testing.T) {
	for _, tt := range []struct{ lifecycle, status, want string }{
		{"sleeping", "stopped", "sleeping"},
		{"stopped", "stopped", "stopped"},
		{"stopped", "sleeping", "sleeping"},
		{"stopped", "idle", "stopped"},
		{"reviving", "sleeping", "restoring"},
		{"running", "idle", "idle"},
		{"running", "running", "running"},
		{"", "idle", "idle"},
		{"", "sleeping", "sleeping"},
		{"stopping", "running", "stopping"},
		{"reviving", "stopped", "restoring"},
		{"archived", "stopped", "archived"},
		{"terminating", "idle", "deleting"},
		{"terminated", "stopped", "deleted"},
		{"error", "stopped", "failed"},
	} {
		t.Run(tt.lifecycle+"_"+tt.status, func(t *testing.T) {
			evt := sandboxEventForClient(sandboxlc.Event{LifecycleState: tt.lifecycle, Status: tt.status})
			row := lifecycleRowToProto(&sandboxlc.Row{LifecycleState: tt.lifecycle, DesiredState: "sleeping", Status: tt.status})
			live := sandboxInstanceToProto(&sandbox.Instance{LifecycleState: tt.lifecycle, Status: sandbox.Status(tt.status)})
			read := sandboxInstanceReadModelToProto(&agentsquery.SandboxInstanceReadModel{LifecycleState: sql.NullString{String: tt.lifecycle, Valid: true}, Status: tt.status})
			operation := lifecycleInstanceToProto(&sandboxcp.LifecycleInstance{LifecycleState: tt.lifecycle, Status: tt.status})
			for source, got := range map[string]string{"stream": evt.RuntimeState, "list": row.RuntimeState, "manager": live.RuntimeState, "read model": read.RuntimeState, "operation": operation.RuntimeState} {
				if got != tt.want {
					t.Errorf("%s: got %q, want %q", source, got, tt.want)
				}
			}
			if tt.lifecycle == "sleeping" && (row.State != "stopped" || row.LifecycleState != "stopped" || evt.LifecycleState != "stopped") {
				t.Error("sleeping must preserve the compatibility labels")
			}
		})
	}
}

func newSandboxRuntimeDB(t *testing.T, name string) *sqlx.DB {
	t.Helper()
	db := pgscratch.New(t, name)
	for _, path := range []string{
		"../../../../orchestrator/sandbox/testdata/sandbox_instances.sql",
		"../../../../database/migrations/sql/postgres/sandbox_usage_records_20260225150000/up.sql",
	} {
		ddl, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		pgscratch.MustExec(t, db, string(ddl))
	}
	return db
}

func TestPGSandboxRuntimeListPreservesObservedStateAndIdlePolicy(t *testing.T) {
	db := newSandboxRuntimeDB(t, "sandbox_runtime_list")
	pgscratch.MustExec(t, db,
		`CREATE TABLE agent_definitions(id text, tenant_id text, sandbox_id text, lifecycle_status text, deleted_at timestamptz)`,
		`INSERT INTO sandbox_instances(id, tenant_id, session_id, backend, image, status, lifecycle_state, desired_state, agent_id, persistent, auto_stop_minutes, stopped_at, last_used_at)
		VALUES
		('sleep','a','s1','docker','img','stopped','sleeping','sleeping','agent',true,30,now(),now()-interval '30 min'),
		('live','a','s2','docker','img','running','running','running','live-agent',true,15,null,now()),
		('busy','a','s3','docker','img','running','running','running','busy-agent',true,0,null,now()),
		('old','a','s4','docker','img','running','running','running','live-agent',true,null,null,now()),
		('other','a','s5','docker','img','running','running','running','other-agent',true,5,null,now()),
		('manual','a','s6','docker','img','running','running','running',null,false,15,null,now()-interval '1 day'),
		('legacy','a','s8','docker','img','stopped','stopped','running','legacy-agent',true,null,now(),now()),
		('offline','a','s9','docker','img','stopped','stopped','running','offline-agent',true,null,now(),now()),
		('foreign','b','s7','docker','img','stopped','sleeping','sleeping',null,false,15,now(),now())`,
		`INSERT INTO agent_definitions VALUES
		('agent','a','sleep','idle',null),('live-agent','a','live','idle',null),
		('busy-agent','a','busy','running',null),('other-agent','b','other','idle',null),
		('legacy-agent','a','legacy','sleeping',null), ('offline-agent','a','offline','idle',null),
		('new-owner','a','old','idle',null)`)
	s := &Server{db: db, lifecycleRepo: sandboxlc.NewRepository(db)}
	ctx := contextkeys.WithTenantID(context.Background(), "a")
	res, err := s.ListSandboxInstances(ctx, connect.NewRequest(&agentspb.ListSandboxInstancesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	results := map[string]*agentspb.SandboxInstance{}
	for _, item := range res.Msg.Instances {
		results[item.Id] = item
	}
	if len(results) != 8 || results["foreign"] != nil {
		t.Fatalf("unexpected inventory for tenant a: %d", len(results))
	}
	for id, want := range map[string]string{"sleep": "sleeping", "live": "idle", "busy": "running", "old": "running", "other": "running", "manual": "running", "legacy": "sleeping", "offline": "stopped"} {
		if got := results[id].GetRuntimeState(); got != want {
			t.Errorf("%s: got %q, want %q", id, got, want)
		}
	}
	// The detail view may open while this gateway's in-memory manager
	// still has the previous machine or no agent binding. Check the real
	// handler against the same rows the list just observed.
	s.sandboxMgr = &sandbox.SandboxManager{}
	cached := make(map[string]*sandbox.Instance)
	for id := range results {
		cached[id] = &sandbox.Instance{
			ID: id, Status: sandbox.StatusStopped, LifecycleState: sandbox.LifecycleStopped,
			Config: sandbox.InstanceConfig{TenantID: "a", SessionID: "previous-" + id},
		}
	}
	s.sandboxMgr.SeedInstancesForTest(cached)
	for id, listed := range results {
		detail, err := s.GetSandboxInstance(ctx, connect.NewRequest(&agentspb.GetSandboxInstanceRequest{SandboxId: id}))
		if err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		got := detail.Msg.Instance
		if got.RuntimeState != listed.RuntimeState || got.LifecycleState != listed.LifecycleState || got.Status != listed.Status {
			t.Errorf("%s: detail %q/%q/%v disagrees with list %q/%q/%v", id, got.RuntimeState, got.LifecycleState, got.Status, listed.RuntimeState, listed.LifecycleState, listed.Status)
		}
		if got.AgentId != listed.AgentId || got.Persistent != listed.Persistent || got.AutoStopInterval != listed.AutoStopInterval ||
			!got.StoppedAt.AsTime().Equal(listed.StoppedAt.AsTime()) || !got.LastUsedAt.AsTime().Equal(listed.LastUsedAt.AsTime()) {
			t.Errorf("%s: detail lost binding, policy or lifecycle timestamps", id)
		}
	}

	sleep := results["sleep"]
	if sleep.GetStoppedAt() == nil || sleep.GetLastUsedAt() == nil || sleep.StoppedAt.AsTime().Sub(sleep.LastUsedAt.AsTime()) != 30*time.Minute {
		t.Error("missing or changed sleep and last use timestamps")
	}
	if sleep.GetAutoStopInterval() != 30 || !results["busy"].GetAutoStopConfigured() || results["busy"].GetAutoStopInterval() != 0 {
		t.Error("expected the saved interval and explicit disabled setting")
	}
}

type runtimeTestExecutor struct{ sandboxlc.Executor }

func (runtimeTestExecutor) ExecuteStop(context.Context, string) (string, error) {
	return "workspace.tar.gz", nil
}

func (runtimeTestExecutor) ExecuteRevive(context.Context, string, string, string) (*sandbox.Instance, error) {
	return &sandbox.Instance{ContainerID: "restored"}, nil
}

// Follow the same persistent sandbox through both requests and both
// reconciliation steps. Only VM I/O is stubbed.
func TestPGSandboxRuntimeSleepWakeCycle(t *testing.T) {
	db := newSandboxRuntimeDB(t, "sandbox_runtime_cycle")
	pgscratch.MustExec(t, db,
		`CREATE TABLE agent_definitions(id text, tenant_id text, sandbox_id text, lifecycle_status text, deleted_at timestamptz, updated_at timestamptz)`,
		`INSERT INTO agent_definitions VALUES ('agent','a','box','idle',null,now())`,
		`INSERT INTO sandbox_instances(id, tenant_id, session_id, backend, image, status, lifecycle_state, desired_state, agent_id, persistent, auto_stop_minutes, last_used_at)
          VALUES ('box','a','session','docker','img','running','running','running','agent',true,30,now()-interval '30 min')`)
	ctx := contextkeys.WithTenantID(context.Background(), "a")
	repo := sandboxlc.NewRepository(db)
	s := &Server{db: db, lifecycleRepo: repo}
	check := func(want string) {
		t.Helper()
		res, err := s.ListSandboxInstances(ctx, connect.NewRequest(&agentspb.ListSandboxInstancesRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Msg.Instances) != 1 {
			t.Fatal("sandbox missing during transition")
		}
		inst := res.Msg.Instances[0]
		if inst.RuntimeState != want || inst.AutoStopInterval != 30 {
			t.Fatalf("wanted %q with 30m policy, got %q with %dm", want, inst.RuntimeState, inst.AutoStopInterval)
		}
		if want == "sleeping" && (inst.StoppedAt == nil || inst.State != "stopped") {
			t.Error("sleeping workspace lost stop time or compatibility state")
		}
		if want == "idle" && inst.StoppedAt != nil {
			t.Error("live workspace has a stale stop time")
		}
	}
	transition := func(desired, pending, settled string) {
		t.Helper()
		if err := repo.SetDesiredState(ctx, "box", desired); err != nil {
			t.Fatal(err)
		}
		check(pending)
		pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET reconcile_locked_by='worker' WHERE id='box'`)
		row, err := repo.GetByID(ctx, "box")
		if err != nil {
			t.Fatal(err)
		}
		next, err := sandboxlc.Step(ctx, runtimeTestExecutor{}, row)
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.ApplyTransition(ctx, "worker", next); err != nil {
			t.Fatal(err)
		}
		check(settled)
	}
	check("idle")
	transition(sandboxlc.DesireSleeping, "stopping", "sleeping")
	transition(sandboxlc.DesireRunning, "restoring", "idle")
	pgscratch.MustExec(t, db, `UPDATE agent_definitions SET lifecycle_status='running' WHERE id='agent'`)
	check("running")
}

func TestPGAgentSandboxStateWithMixedAgentIDs(t *testing.T) {
	db := pgscratch.New(t, "sandbox_runtime_ids")
	const tenant = "10000000-0000-4000-8000-000000000001"
	const agent = "20000000-0000-4000-8000-000000000001"
	const deleted = "20000000-0000-4000-8000-000000000002"
	pgscratch.MustExec(t, db,
		`CREATE TABLE agent_definitions(id uuid, tenant_id uuid, sandbox_id varchar(255), lifecycle_status text, deleted_at timestamptz)`,
		`INSERT INTO agent_definitions VALUES
		('`+agent+`','`+tenant+`','current','idle',null),
		('`+deleted+`','`+tenant+`','removed','idle',now())`)
	instances := []*agentspb.SandboxInstance{
		{Id: "current", TenantId: tenant, AgentId: agent, RuntimeState: "running"},
		{Id: "previous", TenantId: tenant, AgentId: "legacy-non-uuid", RuntimeState: "running"},
		{Id: "removed", TenantId: tenant, AgentId: deleted, RuntimeState: "running"},
	}
	s := &Server{db: db}
	s.applyAgentSandboxState(context.Background(), tenant, instances)
	for i, want := range []string{"idle", "running", "running"} {
		if got := instances[i].RuntimeState; got != want {
			t.Errorf("%s: got %q, want %q", instances[i].Id, got, want)
		}
	}
}
