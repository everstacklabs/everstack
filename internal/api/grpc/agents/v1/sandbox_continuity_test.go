package v1

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestPGSandboxRuntimeContinuity(t *testing.T) {
	db := newSandboxRuntimeDB(t, "sandbox_continuity")
	ctx := contextkeys.WithTenantID(context.Background(), "tenant")
	mgr := sandbox.NewManager(namedCatalogBackend{name: "docker"}, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { _ = mgr.DestroyAll(context.Background()) })
	mgr.SetSnapshotStore(snapshot.NewFromObjectStore(nil, "fixture"))
	mgr.SetWorkspaceMaxBytes(33 << 20)
	s := &Server{db: db, sandboxMgr: mgr, lifecycleRepo: sandboxlc.NewRepository(db)}
	owner := snapshot.WorkspaceOwner{TenantID: "tenant", SandboxID: "box", Incarnation: "inc", RunID: "run"}
	ref := snapshot.WorkspaceRef{Key: snapshot.RunPrefix(owner) + "generation.tar.gz", SHA256: strings.Repeat("b", 64), SizeBytes: 762}
	pgscratch.MustExec(t, db,
		`INSERT INTO sandbox_instances(id, tenant_id, session_id, backend, image, status, lifecycle_state, desired_state, workspace_incarnation, workspace_run_id, stopped_at, sleep_reason)
		 VALUES ('box','tenant','box','docker','image','stopped','archived','archived','inc','run',NOW() - interval '1 hour','idle_timeout'),
		 ('hidden','other','hidden','docker','image','stopped','archived','archived','inc','run',NOW(),'requested')`)
	if _, err := db.Exec(`UPDATE sandbox_instances SET workspace_archive_ref=$1 WHERE id='box'`, ref.String()); err != nil {
		t.Fatal(err)
	}
	mgr.SeedInstancesForTest(map[string]*sandbox.Instance{"box": {ID: "box", Config: sandbox.InstanceConfig{TenantID: "tenant", SessionID: "box"}}})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil) })
	read := func() *agentspb.SandboxContinuity {
		t.Helper()
		list, err := s.ListSandboxInstances(ctx, connect.NewRequest(&agentspb.ListSandboxInstancesRequest{}))
		if err != nil || len(list.Msg.Instances) != 1 {
			t.Fatalf("list: %v, %v", list, err)
		}
		detail, err := s.GetSandboxInstance(ctx, connect.NewRequest(&agentspb.GetSandboxInstanceRequest{SandboxId: "box"}))
		if err != nil {
			t.Fatal(err)
		}
		info := list.Msg.Instances[0].Continuity
		if info == nil || !proto.Equal(info, detail.Msg.Instance.Continuity) {
			t.Fatalf("list/detail mismatch: %v vs %v", info, detail.Msg.Instance.Continuity)
		}
		wire, err := protojson.Marshal(info)
		if err != nil || strings.Contains(string(wire), "generation") || strings.Contains(string(wire), "sha256") || strings.Contains(string(wire), "private-host") {
			t.Errorf("unsafe output: %s %v", wire, err)
		}
		return info
	}
	c := read()
	if c.SaveState != "verified" || c.GetLastVerifiedAt() == nil || c.GetSavedBytes() != 762 || c.GetLimitBytes() != 33<<20 || c.StopReason != "idle_timeout" || !c.DurableStorage {
		t.Fatalf("missing evidence: %v", c)
	}
	for _, foreign := range []string{"tenant_id", "workspace_incarnation", "workspace_run_id"} {
		var keys = map[string]string{"tenant_id": "tenants/tenant/", "workspace_incarnation": "/inc/", "workspace_run_id": "/run/"}
		if _, err := db.Exec("UPDATE sandbox_instances SET workspace_archive_ref=$1 WHERE id='box'", strings.Replace(ref.String(), keys[foreign], "/foreign/", 1)); err != nil {
			t.Fatal(err)
		}
		c = read()
		if c.SaveState != "unverified" || c.SavedBytes != 0 || c.LastVerifiedAt != nil {
			t.Errorf("accepted receipt outside %s: %v", foreign, c)
		}
	}
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET workspace_archive_ref=NULL, workspace_snapshot_ref='/private-host/backup',sleep_reason='private-host'`)
	if c = read(); c.SaveState != "local" || c.StopReason != "" || c.LastVerifiedAt != nil {
		t.Fatalf("legacy local: %v", c)
	}
}

func TestContinuityDistinguishesFailureFromACompletedSave(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct{ state, problem, want string }{
		{"running", "workspace_too_large: detail", "too_large"},
		{"stopping", "", "retrying"},
		{"error", "workspace_restore_failed: detail", "restore_failed"},
		{"archived", "workspace_needs_attention: detail", "unavailable"},
		{"sleeping", "", "none"},
		{"running", "", "none"},
	} {
		row := sandboxlc.Row{LifecycleState: tc.state, ReconcileAttempts: 1, Error: sql.NullString{String: tc.problem, Valid: tc.problem != ""}, WorkspaceVerifiedAt: sql.NullTime{Time: time.Now().Add(-time.Hour), Valid: true}}
		c := s.sandboxContinuity(&row)
		if c.SaveState != tc.want || c.LastVerifiedAt == nil || c.SavedBytes != 0 {
			t.Errorf("%s, %s got %v", tc.state, tc.problem, c)
		}
	}
}
