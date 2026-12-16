package v1

import (
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
)

func TestProductionSplitMachineOwner(t *testing.T) {
	s, listed, targets := productionRPCFixture(t)
	mgr, store := s.sandboxMgr, s.sandboxApps.Projects
	mgr.SetDBForTest(store.DB)
	mgr.SetReleaseAccess(nil)
	org := uuid.NewString()
	_, err := store.DB.Exec(`UPDATE sandbox_instances SET tenant_id=$1::text, name='alias-'||id,
        config=jsonb_build_object('tenant_id',$1::text,'session_id',session_id)`, org)
	require.NoError(t, err)
	for _, target := range targets {
		inst, ok := mgr.GetBySandboxID(target.id)
		require.True(t, ok)
		inst.Config.TenantID = org
	}

	server := machineTransports(t, s)
	methods := machineMethods(t)
	ctx := machineCallers[2].context(t.Context(), org)
	scope := sandbox.TenantInstanceScope{TenantID: org}
	for _, source := range []string{"live", "database"} {
		if source == "database" {
			mgr.SeedInstancesForTest(nil)
			mgr.SeedSessionsForTest(nil)
		}
		t.Run(source, func(t *testing.T) {
			for _, target := range targets {
				id, session := target.id, "sid-"+target.id
				// Prove the legacy backend tenant actually resolves the row.
				inst, ok := s.lookupOwnedSandbox(ctx, map[string]string{"session_id": session}, org)
				require.True(t, ok)
				require.Equal(t, listed, inst.EffectiveTenantID())
				t.Run(id+"/job", func(t *testing.T) {
					_, err := s.jobSandboxID(ctx, session, "", org)
					require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
				})
				t.Run(id+"/session", func(t *testing.T) {
					require.Equal(t, connect.CodeNotFound, connect.CodeOf(s.requireOwnedSandboxSession(ctx, session, org)))
					for _, op := range methods {
						switch op.name {
						case "DestroySandbox", "ExposePort", "UnexposePort", "CreateCron", "CreateWebhook":
							require.Equal(t, op.blocked(codes.NotFound), server.call(t, ctx, op, target, false), op.name)
						}
					}
				})
				t.Run(id+"/machine", func(t *testing.T) {
					for _, op := range methods {
						for _, alias := range []bool{false, true} {
							msg, path := op.request(t, target, alias)
							if m, ok := msg.(sandboxIDCarrier); !ok || m.GetSandboxId() == "" {
								continue
							}
							require.Equal(t, connect.CodeNotFound, connect.CodeOf(s.checkTransportOwnership(ctx, msg)), op.name)
							require.Equal(t, op.blocked(codes.NotFound), server.callRequest(t, ctx, op, msg, path), op.name)
						}
					}
				})
				t.Run(id+"/lookup", func(t *testing.T) {
					_, err := s.GetSandboxInstance(ctx, connect.NewRequest(&pb.GetSandboxInstanceRequest{SandboxId: id}))
					require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
					require.Nil(t, s.resolveSandboxByScope(ctx, id, scope))
				})
			}
		})
	}
	s.SetSandboxOwnershipEnforce(false)
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(s.checkSandboxOwnership(ctx, &pb.StopSandboxRequest{SandboxId: "main"})))
	s.SetSandboxOwnershipEnforce(true)
	delete(store.Instances, listed)
	require.NoError(t, s.checkSandboxOwnership(ctx, &pb.StopSandboxRequest{SandboxId: "main"}))
	require.NoError(t, s.requireOwnedSandboxSession(ctx, "sid-main", org))
	_, err = s.jobSandboxID(ctx, "sid-main", "", org)
	require.NoError(t, err)
}
