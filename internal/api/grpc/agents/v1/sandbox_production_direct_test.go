package v1

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/mcp/serverprovider"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/stretchr/testify/require"
)

func TestInProcessMachineCalls(t *testing.T) {
	s, tenant, targets := productionRPCFixture(t)
	store := s.sandboxApps.Projects
	backend := &commandCaptureBackend{}
	mgr := sandbox.NewManager(backend, sandbox.GlobalSandboxConfig{})
	mgr.SetProductionPolicy(store)
	live := map[string]*sandbox.Instance{}
	for _, target := range targets {
		inst, ok := s.sandboxMgr.GetBySandboxID(target.id)
		require.True(t, ok)
		live[target.id] = inst
	}
	mgr.SeedLiveInstancesForTest(live)
	s.SetSandboxManager(mgr)
	s.SetLifecycleRepo(sandboxlc.NewRepository(store.DB))
	p := serverprovider.New(serverprovider.Deps{Sandboxes: s, WriteTools: mcpWriteOptIn{}})
	mcp := func(ctx context.Context, name, id string) error {
		_, err := p.CallTool(contextkeys.WithAPIKeyID(ctx, "key"), tenant, name, map[string]interface{}{"sandbox_id": id, "command": "echo ok"})
		return err
	}
	state := func(id, want string) {
		t.Helper()
		var actual string
		require.NoError(t, store.DB.Get(&actual, `SELECT desired_state FROM sandbox_instances WHERE id=$1`, id))
		require.Equal(t, want, actual)
	}
	owner := machineCallers[0].context(t.Context(), tenant)
	member := machineCallers[2].context(t.Context(), tenant)
	for _, target := range targets {
		id := target.id
		alias := "alias-" + id
		for _, caller := range []context.Context{member, owner} {
			for _, name := range []string{"sandbox_exec", "sandbox_stop"} {
				for _, addr := range []string{id, alias} {
					require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(mcp(caller, name, addr)), name)
				}
			}
		}
		require.Empty(t, backend.request.Command)
		state(id, "running")
		for _, actor := range machineCallers {
			ctx := actor.context(t.Context(), tenant)
			_, execErr := s.ExecuteSandboxCommand(ctx, alias, "echo ok", time.Second)
			_, stopErr := s.StopSandbox(ctx, connect.NewRequest(&pb.StopSandboxRequest{SandboxId: alias}))
			if !actor.production {
				require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(execErr), actor.name)
				require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(stopErr), actor.name)
				require.Empty(t, backend.request.Command)
				state(id, "running")
				continue
			}
			require.NoError(t, execErr)
			require.NoError(t, stopErr)
			require.NotEmpty(t, backend.request.Command)
			state(id, "sleeping")
			backend.request = sandbox.ExecRequest{}
			_, err := store.DB.Exec(`UPDATE sandbox_instances SET desired_state='running' WHERE id=$1`, id)
			require.NoError(t, err)
		}
	}
	_, err := store.DB.Exec("ALTER TABLE hosting_placements RENAME TO unavailable_placements")
	require.NoError(t, err)
	for _, name := range []string{"sandbox_exec", "sandbox_stop"} {
		require.Equal(t, connect.CodeUnavailable, connect.CodeOf(mcp(member, name, "main")))
	}
	require.Empty(t, backend.request.Command)
	state("main", "running")
	s.sandboxApps.Projects = nil
	mgr.SetProductionPolicy(nil)
	for _, name := range []string{"sandbox_exec", "sandbox_stop"} {
		require.NoError(t, mcp(member, name, "main"))
	}
	require.NotEmpty(t, backend.request.Command)
	state("main", "sleeping")
}
