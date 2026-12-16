package v1

import (
	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"slices"
	"testing"
)

func TestProductionDesktopOperations(t *testing.T) {
	rpc, tenant, targets, guest := productionAccessFixture(t)
	member := machineCallers[2].context(t.Context(), tenant)
	agent := sandbox.WithAgentSandbox(machineCallers[0].context(t.Context(), tenant))
	method := machineMethod{name: "ComputerUse", method: "POST"}
	ops := append(slices.Clone(desktopOperations), "control/acquire", "control/renew", "control/release", "recording/start", "recording/stop", "unknown")
	for _, target := range targets {
		for _, op := range ops {
			t.Run(target.id+"/"+op, func(t *testing.T) {
				guest.calls = nil
				m := &pb.ComputerUseRequest{SandboxId: "alias-" + target.id, Op: op}
				path := "/v1/sandbox/instances/" + m.SandboxId + "/computer/" + op
				switch op {
				case "desktop/status", "displays", "screenshot":
					// Fixed observations still use the existing desktop grants.
					require.Equal(t, method.blocked(codes.OK), rpc.callRequest(t, member, method, m, path))
					require.Len(t, guest.calls, 3)
				default:
					require.Equal(t, method.blocked(codes.PermissionDenied), rpc.callRequest(t, member, method, m, path))
					_, err := rpc.server.ComputerUse(agent, connect.NewRequest(m))
					require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
					require.Empty(t, guest.calls)
				}
			})
		}
	}
}
