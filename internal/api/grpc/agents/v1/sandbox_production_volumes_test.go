package v1

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	"github.com/everstacklabs/everstack/internal/storage"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

type purgeProbe struct {
	storage.ObjectStore
	calls int
}

func (p *purgeProbe) List(context.Context, string, string) ([]storage.BucketObject, error) {
	p.calls++
	return nil, errors.New("stop at first storage access")
}

func TestProductionVolumeTransports(t *testing.T) {
	rpc, tenant, _, _ := productionAccessFixture(t)
	s := rpc.server
	probe := &purgeProbe{}
	s.SetVolumeStore(probe, "configured")
	_, err := s.db.Exec(`INSERT INTO sandbox_volumes(id,tenant_id,name) VALUES ('disk-a',$1,'A'),('disk-b',$1,'B'),('other',$1,'Other')`, tenant)
	require.NoError(t, err)
	pgscratch.MustExec(t, s.db, `INSERT INTO sandbox_volume_mounts(sandbox_id,volume_id,tenant_id,mount_path)
 SELECT id,'disk-a',tenant_id,'/data' FROM sandbox_instances WHERE id='main'`)
	_, err = s.db.Exec(`UPDATE sandbox_instances SET config=jsonb_build_object('env_vars',jsonb_build_object(
 'SANDBOX_MOUNTS_JSON',jsonb_build_array(jsonb_build_object('type','r2','bucket',$1::text,'subpath','volumes/disk-b','secret_access_key','DO_NOT_RETURN'))::text))
 WHERE id='peer'`, volstore.BucketName(tenant))
	require.NoError(t, err)
	create := machineMethod{name: "CreateSandbox", method: "POST", path: "/v1/sandbox"}
	remove := machineMethod{name: "DeleteSandboxVolume", method: "DELETE", path: "/v1/volumes/{volume_id}"}
	for _, id := range []string{"disk-a", "disk-b"} {
		t.Run(id, func(t *testing.T) {
			attach := &pb.CreateSandboxRequest{TemplateId: "stop-before-guest", Mounts: []*pb.StorageMount{
				{Type: "everstack-volume", Bucket: "other", MountPath: "/unrelated"},
				{Type: "everstack-volume", Bucket: id, MountPath: "/data", ReadOnly: true},
			}}
			del := &pb.DeleteSandboxVolumeRequest{VolumeId: id}
			for _, caller := range machineCallers {
				t.Run(caller.name, func(t *testing.T) {
					ctx := caller.context(t.Context(), tenant)
					before := probe.calls
					mountCode, deleteCode := codes.PermissionDenied, codes.PermissionDenied
					if caller.production {
						mountCode = codes.InvalidArgument
					}
					if caller.production && caller.remove {
						deleteCode = codes.Internal
					}
					require.Equal(t, create.blocked(mountCode), rpc.callRequest(t, ctx, create, attach, create.path))
					require.Equal(t, remove.blocked(deleteCode), rpc.callRequest(t, ctx, remove, del, "/v1/volumes/"+id))
					if deleteCode == codes.PermissionDenied {
						require.Equal(t, before, probe.calls)
					} else {
						require.Equal(t, before+3, probe.calls)
					}
				})
			}
			agent := sandbox.WithAgentSandbox(machineCallers[0].context(t.Context(), tenant))
			require.Equal(t, create.blocked(codes.PermissionDenied), rpc.callRequest(t, agent, create, attach, create.path))
			require.Equal(t, remove.blocked(codes.PermissionDenied), rpc.callRequest(t, agent, remove, del, "/v1/volumes/"+id))
			ctx := machineCallers[2].context(t.Context(), tenant)
			raw := &pb.CreateSandboxRequest{TemplateId: "stop-before-guest", Mounts: []*pb.StorageMount{
				{Type: "r2", Bucket: volstore.BucketName(tenant), Subpath: "volumes/" + id + "/dir", MountPath: "/data"}}}
			require.Equal(t, create.blocked(codes.PermissionDenied), rpc.callRequest(t, ctx, create, raw, create.path))
			// The purge lists a prefix before deleting its database row.
			// A nested path must never be treated as a separate volume ID.
			before := probe.calls
			child := &pb.DeleteSandboxVolumeRequest{VolumeId: id + "/cache"}
			require.Equal(t, remove.blocked(codes.NotFound), rpc.callRequest(t, ctx, remove, child, "/v1/volumes/"+child.VolumeId))
			require.Equal(t, before, probe.calls)
			store := s.sandboxApps.Projects
			s.sandboxApps.Projects = nil
			require.Equal(t, create.blocked(codes.InvalidArgument), rpc.callRequest(t, ctx, create, attach, create.path))
			require.Equal(t, remove.blocked(codes.Internal), rpc.callRequest(t, ctx, remove, del, "/v1/volumes/"+id))
			s.sandboxApps.Projects = store
		})
	}
	s.SetVolumeStore(nil, "")
	member := machineCallers[2].context(t.Context(), tenant)
	_, err = s.DeleteSandboxVolume(member, connect.NewRequest(&pb.DeleteSandboxVolumeRequest{VolumeId: "other"}))
	require.NoError(t, err)
	other := machineCallers[0].context(t.Context(), "foreign")
	for _, id := range []string{"disk-a", "absent"} {
		_, err = s.DeleteSandboxVolume(other, connect.NewRequest(&pb.DeleteSandboxVolumeRequest{VolumeId: id}))
		require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	}
}

func TestProductionVolumeWriters(t *testing.T) {
	rpc, tenant, _, guest := productionAccessFixture(t)
	s := rpc.server
	mgr := sandbox.NewManager(guest, sandbox.DefaultGlobalSandboxConfig())
	mgr.SetProductionPolicy(s.productionProjects())
	mgr.SetDBForTest(s.db)
	s.SetSandboxManager(mgr)
	t.Cleanup(func() { mgr.SetDBForTest(nil); mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	s.sandboxMgr.SetTenantTierResolver(func(string) string { return "enterprise" })
	pgscratch.MustExec(t, s.db, `INSERT INTO sandbox_volumes(id,tenant_id,name) SELECT 'attached',tenant_id,'A' FROM sandbox_instances WHERE id='peer';
 INSERT INTO sandbox_volume_mounts(tenant_id,volume_id,sandbox_id,mount_path) SELECT tenant_id,'attached',id,'/data' FROM sandbox_instances WHERE id='peer'`)
	mounts, err := json.Marshal([]sandbox.StorageMountConfig{{Type: "r2", Bucket: volstore.BucketName(tenant), SubPath: "volumes/attached", MountPath: "/data"}})
	require.NoError(t, err)
	cfg := sandbox.DefaultSandboxConfig()
	cfg.EnvVars = map[string]string{"SANDBOX_MOUNTS_JSON": string(mounts)}
	member := machineCallers[2].context(t.Context(), tenant)
	owner := machineCallers[0].context(t.Context(), tenant)
	create := func(ctx context.Context, session string) error {
		_, err := s.createSandboxAsync(ctx, trace.SpanFromContext(ctx), session, tenant, cfg, "", "")
		return err
	}
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(create(member, "blocked")))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(create(sandbox.WithAgentSandbox(owner), "agent-blocked")))
	require.NoError(t, create(owner, "accepted"))
	var count int
	require.NoError(t, s.db.Get(&count, `SELECT count(*) FROM sandbox_instances WHERE session_id IN ('blocked','agent-blocked')`))
	require.Zero(t, count)
	pgscratch.MustExec(t, s.db, `UPDATE sandbox_instances SET lifecycle_state='running',status='running',desired_state='running' WHERE session_id='accepted'`)
	op := machineMethod{name: "RecreateSandbox", method: "POST", path: "/v1/sandbox/recreate"}
	msg := &pb.RecreateSandboxRequest{SandboxId: "sbx_accepted", SessionId: "copied"}
	require.Equal(t, op.blocked(codes.PermissionDenied), rpc.callRequest(t, member, op, msg, op.path))
	_, err = s.sandboxMgr.GetOrCreate(member, "direct", tenant, cfg)
	require.ErrorIs(t, err, sandbox.ErrProductionForbidden)
	_, err = s.sandboxMgr.GetOrCreateAsync(member, "direct-async", tenant, cfg)
	require.ErrorIs(t, err, sandbox.ErrProductionForbidden)
	require.NoError(t, s.db.Get(&count, `SELECT count(*) FROM sandbox_instances WHERE session_id IN ('direct','direct-async','copied')`))
	require.Zero(t, count)
	pgscratch.MustExec(t, s.db, `ALTER TABLE hosting_placements RENAME TO missing_access`)
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(create(member, "no-store")))
	_, err = s.DeleteSandboxVolume(member, connect.NewRequest(&pb.DeleteSandboxVolumeRequest{VolumeId: "attached"}))
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

func TestPurgeDuringSandboxCreation(t *testing.T) {
	rpc, tenant, _, guest := productionAccessFixture(t)
	s := rpc.server
	mgr := sandbox.NewManager(guest, sandbox.DefaultGlobalSandboxConfig())
	mgr.SetProductionPolicy(s.productionProjects())
	mgr.SetDBForTest(s.db)
	mgr.SetTenantTierResolver(func(string) string { return "enterprise" })
	s.SetSandboxManager(mgr)
	t.Cleanup(func() { mgr.SetDBForTest(nil); mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	pgscratch.MustExec(t, s.db, `INSERT INTO sandbox_volumes(id,tenant_id,name) SELECT 'empty',tenant_id,'Empty' FROM sandbox_instances WHERE id='peer'`)
	member := machineCallers[2].context(t.Context(), tenant)
	release, err := s.productionProjects().LockVolumeDelete(member, tenant, "empty")
	require.NoError(t, err)
	defer release()
	create := machineMethod{name: "CreateSandbox", method: "POST", path: "/v1/sandbox"}
	msg := &pb.CreateSandboxRequest{TemplateId: "stop-before-guest", Mounts: []*pb.StorageMount{{Type: "everstack-volume", Bucket: "empty", MountPath: "/mnt/data"}}}
	require.Equal(t, create.blocked(codes.Unavailable), rpc.callRequest(t, member, create, msg, create.path))

	cfg := sandbox.DefaultSandboxConfig()
	mounts, err := json.Marshal([]sandbox.StorageMountConfig{{Type: "r2", Bucket: volstore.BucketName(tenant), SubPath: "volumes/empty", MountPath: "/mnt/data"}})
	require.NoError(t, err)
	cfg.EnvVars = map[string]string{"SANDBOX_MOUNTS_JSON": string(mounts)}
	_, err = s.createSandboxAsync(member, trace.SpanFromContext(member), "queued", tenant, cfg, "", "")
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	_, err = mgr.GetOrCreate(member, "direct", tenant, cfg)
	require.ErrorIs(t, err, sandbox.ErrProductionUnavailable)
	_, err = mgr.GetOrCreateAsync(member, "async", tenant, cfg)
	require.ErrorIs(t, err, sandbox.ErrProductionUnavailable)
	var count int
	require.NoError(t, s.db.Get(&count, `SELECT count(*) FROM sandbox_instances WHERE session_id IN ('queued','direct','async')`))
	require.Zero(t, count)
	release()
	_, err = s.createSandboxAsync(member, trace.SpanFromContext(member), "queued", tenant, cfg, "", "")
	require.NoError(t, err)
}
