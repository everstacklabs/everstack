package sandbox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/sandbox"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"github.com/spf13/cobra"
)

type recoveryCLIHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
	t        *testing.T
	captures int
}

func (h *recoveryCLIHandler) CaptureSandboxCheckpoint(_ context.Context, r *connect.Request[agentspb.CaptureSandboxCheckpointRequest]) (*connect.Response[agentspb.SandboxRecoveryOperation], error) {
	h.captures++
	if r.Header().Get("x-evs-api-key") != "test-key" || r.Msg.SandboxId != "source" || r.Msg.IdempotencyKey != "retry-key" || r.Msg.RetentionSeconds != 3600 {
		h.t.Fatalf("incorrect capture request: %+v", r.Msg)
	}
	return connect.NewResponse(&agentspb.SandboxRecoveryOperation{OperationId: "operation", Kind: "capture", State: "completed", CheckpointId: "point"}), nil
}
func (h *recoveryCLIHandler) ForkSandbox(_ context.Context, r *connect.Request[agentspb.ForkSandboxRequest]) (*connect.Response[agentspb.ForkSandboxResponse], error) {
	if r.Msg.SandboxId != "source" || r.Msg.IdempotencyKey != "retry-key" || r.Msg.Mode != "filesystem" || !r.Msg.RequireReflink {
		h.t.Fatalf("incorrect fork request: %+v", r.Msg)
	}
	return connect.NewResponse(&agentspb.ForkSandboxResponse{OperationId: "fork", SandboxId: "child", State: "pending"}), nil
}
func TestRecoveryCLIRequestsAndStructuredOutput(t *testing.T) {
	h := &recoveryCLIHandler{t: t}
	_, handler := agentsconnect.NewAgentsServiceHandler(h)
	server := httptest.NewServer(handler)
	defer server.Close()
	t.Setenv("EVS_API_URL", server.URL)
	t.Setenv("EVS_API_KEY", "test-key")
	t.Setenv("EVS_TENANT_ID", "")
	t.Setenv("HOME", t.TempDir())
	for _, args := range [][]string{{"sandbox", "checkpoints", "capture", "source", "--idempotency-key", "retry-key", "--retention", "1h", "--wait", "--json"}, {"sandbox", "fork", "source", "--idempotency-key", "retry-key", "--require-reflink", "--json"}} {
		root := &cobra.Command{Use: "evs"}
		cmdutil.AddGlobalFlags(root)
		root.AddCommand(sandbox.New())
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		var response map[string]any
		if err := json.Unmarshal(out.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response["operation_id"] == nil {
			t.Fatalf("missing operation status: %s", out.String())
		}
	}
	if h.captures != 1 {
		t.Fatalf("capture retried %d times", h.captures)
	}
}
