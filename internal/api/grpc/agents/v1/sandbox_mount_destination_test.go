package v1

import (
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func TestProductionVolumeDestination(t *testing.T) {
	rpc, tenant, _, _ := productionAccessFixture(t)
	s := rpc.server
	pgscratch.MustExec(t, s.db, `INSERT INTO sandbox_instances(id,tenant_id,instance_id,session_id,backend,image,lifecycle_state,workspace_incarnation)
 SELECT 'sbx_target',tenant_id,instance_id,'target',backend,image,'running','inc-target' FROM sandbox_instances WHERE id='peer';
 INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted)
 SELECT id,'active',workspace_incarnation,workspace_run_id,2,false FROM sandbox_instances WHERE id='sbx_target'`)
	create := machineMethod{name: "CreateSandbox", method: "POST", path: "/v1/sandbox"}
	for _, mount := range []*pb.StorageMount{
		{Type: "everstack-volume", Bucket: "unrelated", MountPath: "/data"},
		{Type: "r2", Bucket: volstore.BucketName(tenant), Subpath: "elsewhere", MountPath: "/data"},
	} {
		msg := &pb.CreateSandboxRequest{TemplateId: "stop-before-guest", SessionId: "target", Mounts: []*pb.StorageMount{mount}}
		for _, caller := range machineCallers {
			ctx := caller.context(t.Context(), tenant)
			require.Equal(t, create.blocked(codes.PermissionDenied), rpc.callRequest(t, ctx, create, msg, create.path), caller.name)
		}
		store := s.sandboxApps.Projects
		s.sandboxApps.Projects = nil
		require.Equal(t, create.blocked(codes.InvalidArgument), rpc.callRequest(t, machineCallers[0].context(t.Context(), tenant), create, msg, create.path))
		s.sandboxApps.Projects = store
	}
}
