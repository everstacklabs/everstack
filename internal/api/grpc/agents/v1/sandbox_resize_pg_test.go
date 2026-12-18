package v1

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func resizeFixture(t *testing.T) (*Server, context.Context) {
	t.Helper()
	// Use the managed lifecycle so the legacy reaper cannot sweep the
	// partially initialized manager while we attach its database.
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")
	db := newSandboxRuntimeDB(t, "saved_resize")
	for _, migration := range []string{"sandbox_apps_20261212000200", "sandbox_app_releases_20261212000300"} {
		ddl, err := os.ReadFile("../../../../database/migrations/sql/postgres/" + migration + "/up.sql")
		if err != nil {
			t.Fatal(err)
		}
		pgscratch.MustExec(t, db, string(ddl))
	}
	owner := snapshot.WorkspaceOwner{TenantID: "one", SandboxID: "box", Incarnation: "inc", RunID: "run"}
	ref := snapshot.WorkspaceRef{Key: snapshot.RunPrefix(owner) + "saved.tar.gz", SHA256: strings.Repeat("b", 64), SizeBytes: 705}
	_, err := db.Exec(`INSERT INTO sandbox_instances (id,tenant_id,session_id,name,backend,image,config,lifecycle_state,status,desired_state,
  workspace_incarnation,workspace_run_id,workspace_archive_ref,stopped_at,workspace_verified_at, sleep_reason)
  VALUES('box','one','session','owl','firecracker-agent','python',
   '{"cpu_limit":1,"memory_mb":1024,"disk_mb":20480,"tenant_id":"one","session_id":"session",
      "env_vars":{"SANDBOX_COMPUTER_USE":"1","PRIVATE":"must-not-appear"},"repo_host_path":"/sensitive","retained":22}',
      'sleeping','stopped','sleeping','inc','run',$1,now(),now(),'requested')`, ref.String())
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_usage_records(sandbox_id,session_id,tenant_id,backend,lifecycle_event,period_start,period_end,
    duration_seconds,cpu_limit,memory_mb,disk_mb,cost_total_usd)
    VALUES ('box','session','one','firecracker-agent','stop',now()-interval '12 seconds',now(),12,1,1024,20480,0.0123)`)
	mgr := sandbox.NewManager(namedCatalogBackend{name: "firecracker-agent"}, sandbox.GlobalSandboxConfig{})
	mgr.SetManagedMachineProfilesRequired(true)
	mgr.SetTenantTierResolver(func(string) string { return "pro" })
	mgr.SetDBForTest(db)
	mgr.SetSnapshotStore(snapshot.NewFromObjectStore(nil, "test"))
	// Intentionally stale cached instance without the user-defined name.
	mgr.SeedInstancesForTest(map[string]*sandbox.Instance{"session": {ID: "box", Status: sandbox.StatusStopped, Config: sandbox.InstanceConfig{
		TenantID: "one", SessionID: "session", CPULimit: 1, MemoryMB: 1024, DiskMB: 20480,
	}}})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	return &Server{db: db, sandboxMgr: mgr, lifecycleRepo: sandboxlc.NewRepository(db)}, contextkeys.WithTenantID(t.Context(), "one")
}

func TestPGResizeSandboxReadsPriceAndPlanFromCurrentState(t *testing.T) {
	s, ctx := resizeFixture(t)
	read := func(cpu float64, ram int64) string {
		t.Helper()
		res, err := s.GetSandboxInstance(ctx, connect.NewRequest(&pb.GetSandboxInstanceRequest{SandboxId: "box"}))
		if err != nil {
			t.Fatal(err)
		}
		list, err := s.ListSandboxInstances(ctx, connect.NewRequest(&pb.ListSandboxInstancesRequest{}))
		if err != nil || len(list.Msg.Instances) != 1 {
			t.Fatal(err)
		}
		detail := res.Msg.Instance
		for _, ob := range []*pb.SandboxInstance{list.Msg.Instances[0], detail} {
			wire, _ := protojson.Marshal(ob)
			if strings.Contains(string(wire), "must-not-appear") || strings.Contains(string(wire), "sensitive") {
				t.Fatal("leaked private guest config")
			}
			cfg := ob.GetConfig().GetFields()
			if ob.Name != "owl" || ob.ResizeRevision == "" || ob.ResizeRevision != detail.ResizeRevision || ob.BillingStartedAt != nil ||
				ob.GetLastComputeCostUsd() != 0.0123 || ob.RuntimeState != "sleeping" || ob.Continuity.GetSaveState() != "verified" ||
				cfg["cpu_limit"].GetNumberValue() != cpu || cfg["memory_mb"].GetNumberValue() != float64(ram) || !cfg["computer_use"].GetBoolValue() {
				t.Fatalf("stale size, name or receipt: %s", wire)
			}
		}
		if detail.Config.Fields["cpuLimit"].GetNumberValue() != cpu || detail.Config.Fields["memoryMb"].GetNumberValue() != float64(ram) {
			t.Fatal("detail aliases disagree")
		}
		return detail.ResizeRevision
	}
	rev := read(1, 1024)
	req := &pb.ResizeSandboxRequest{SandboxId: "box", CpuMillicores: 2000, MemoryMb: 2048, ExpectedRevision: rev}
	resize := func(ctx context.Context, request *pb.ResizeSandboxRequest) error {
		res, err := s.ResizeSandbox(ctx, connect.NewRequest(request))
		if err == nil && (res.Msg.IsRunning || res.Msg.EffectiveAt != "on next start" || res.Msg.UpdatedAt == "") {
			t.Fatal("wrong resize timing")
		}
		return err
	}
	caps, err := apikey.PermissionCapabilities("restricted", []string{"sandboxes.read"})
	if err != nil {
		t.Fatal(err)
	}
	if err := resize(contextkeys.WithAPIKeySurfaces(ctx, caps), req); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("read-only resize", err)
	}
	if err := resize(contextkeys.WithTenantID(ctx, "other"), req); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal("foreign resize", err)
	}
	for _, bad := range []*pb.ResizeSandboxRequest{
		{SandboxId: "box"}, {SandboxId: "box", CpuMillicores: 1000, DiskMb: -1}, {SandboxId: "box", MemoryMb: 1024, DiskMb: 20480},
		{SandboxId: "box", CpuMillicores: 8000, MemoryMb: 8192}, {SandboxId: "box", CpuMillicores: 1250, MemoryMb: 2048},
	} {
		if err := resize(ctx, bad); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatal("invalid size", err)
		}
	}
	if err := resize(ctx, req); err != nil {
		t.Fatal(err)
	}
	changed := read(2, 2048)
	if changed == rev {
		t.Fatal("revision unchanged")
	}
	if err := resize(ctx, req); err != nil || read(2, 2048) != changed {
		t.Fatal("same size replay changed the receipt", err)
	}
	req.CpuMillicores = 500
	req.MemoryMb = 512
	if err := resize(ctx, req); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatal("stale resize", err)
	}
	req.ExpectedRevision = changed
	if err := resize(ctx, req); err != nil {
		t.Fatal(err)
	}
	read(.5, 512)
	var intact bool
	if err := s.db.Get(&intact, `SELECT config->>'retained'='22' AND config->'env_vars'->>'PRIVATE'='must-not-appear' AND
  workspace_run_id='run' AND sleep_reason='requested' AND (SELECT count(*)=1 AND min(cpu_limit)=1 AND min(memory_mb)=1024 FROM sandbox_usage_records)
  FROM sandbox_instances WHERE id='box'`); err != nil || !intact {
		t.Fatal("resize disturbed saved data or historical usage", err)
	}
	cfg, _, err := s.sandboxMgr.GetInstanceConfig(ctx, "box")
	if err != nil || cfg.CPULimit != .5 || cfg.MemoryMB != 512 || cfg.DiskMB != 20480 {
		t.Fatal("wake would use stale size", err)
	}
}

func TestPGResizeSandboxLosesToConcurrentStateChange(t *testing.T) {
	s, ctx := resizeFixture(t)
	before, err := s.lifecycleRepo.GetByID(ctx, "box")
	if err != nil {
		t.Fatal(err)
	}
	size := sandbox.ManagedMachineProfiles[2]
	if _, err := s.lifecycleRepo.ResizeSavedMachine(ctx, "other", before, size); !errors.Is(err, sandboxlc.ErrNotFound) {
		t.Fatal(err)
	}
	for _, change := range []string{
		"reconcile_locked_by='other'", "instance_id='other'", "desired_state='running'", "status='running'", "billing_started_at=now()", "billing_ended_at=now()",
		"destroyed_at=now()", "agent_id='someone'", "persistent=true", "workspace_archive_ref=null", "workspace_incarnation='new'",
		"workspace_run_id='other'", "error='failed'", "container_id='active'", "config=config||'{\"keep\":true}'",
	} {
		t.Run(change, func(t *testing.T) {
			if _, err := s.db.Exec("UPDATE sandbox_instances SET " + change + " WHERE id='box'"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.lifecycleRepo.ResizeSavedMachine(ctx, "one", before, size); !errors.Is(err, sandboxlc.ErrResizeConflict) {
				t.Fatal("stale update", err)
			}
			if _, err := s.db.Exec(`UPDATE sandbox_instances SET reconcile_locked_by=null, instance_id=null, desired_state='sleeping',status='stopped',
    billing_started_at=null,billing_ended_at=null,destroyed_at=null,agent_id=null,persistent=false,workspace_archive_ref=$1,workspace_incarnation='inc',
    workspace_run_id='run',error=null,container_id=null,config=config-'keep'`, before.WorkspaceArchiveRef.String); err != nil {
				t.Fatal(err)
			}
		})
	}
	if _, err := s.db.Exec(`UPDATE sandbox_instances SET status='archived',desired_state='archived',lifecycle_state='archived'`); err != nil {
		t.Fatal(err)
	}
	before, err = s.lifecycleRepo.GetByID(ctx, "box")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, s.db, `INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision)
 VALUES ('box','one','inc','run','app',3000,'/',false,true,1)`)
	if _, err := s.lifecycleRepo.ResizeSavedMachine(ctx, "one", before, size); !errors.Is(err, sandboxlc.ErrResizeConflict) {
		t.Fatal("resized a published app", err)
	}
	pgscratch.MustExec(t, s.db, "DELETE FROM sandbox_apps")
	for _, change := range []func(*sandboxlc.Row){
		func(r *sandboxlc.Row) { r.WorkspaceRunID = "old" },
		func(r *sandboxlc.Row) { r.WorkspaceArchiveRef.String = "" }, func(r *sandboxlc.Row) { r.Persistent = true },
		func(r *sandboxlc.Row) { r.AgentID.String = "agent" }, func(r *sandboxlc.Row) { r.BillingStartedAt.Valid = true },
		func(r *sandboxlc.Row) { r.BillingEndedAt.Valid = true }, func(r *sandboxlc.Row) { r.Config = []byte("{}") },
	} {
		copy := before
		change(&copy)
		if _, revision := copy.SavedMachine(); revision != "" {
			t.Fatal("showed unsafe size option")
		}
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, size := range []sandbox.MachineProfile{sandbox.ManagedMachineProfiles[0], sandbox.ManagedMachineProfiles[2]} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.lifecycleRepo.ResizeSavedMachine(ctx, "one", before, size)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	var successes int
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, sandboxlc.ErrResizeConflict) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("wanted one writer, got %d", successes)
	}
	before, err = s.lifecycleRepo.GetByID(ctx, "box")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.lifecycleRepo.SetDesiredState(ctx, "box", sandboxlc.DesireRunning); err != nil {
		t.Fatal(err)
	}
	if _, err := s.lifecycleRepo.ResizeSavedMachine(ctx, "one", before, size); !errors.Is(err, sandboxlc.ErrResizeConflict) {
		t.Fatal("resized a waking sandbox", err)
	}
}
