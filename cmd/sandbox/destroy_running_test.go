package sandbox_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	"github.com/everstacklabs/everstack/cmd/sandbox"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
)

type destroyHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
	mu         sync.Mutex
	terminated bool
	calls      []string
}

func (h *destroyHandler) GetSandboxInstance(context.Context, *connect.Request[agentspb.GetSandboxInstanceRequest]) (*connect.Response[agentspb.GetSandboxInstanceResponse], error) {
	return connect.NewResponse(&agentspb.GetSandboxInstanceResponse{Instance: &agentspb.SandboxInstance{Id: "sbx-1", SessionId: "manual_1"}}), nil
}

func (h *destroyHandler) DestroySandbox(context.Context, *connect.Request[agentspb.DestroySandboxRequest]) (*connect.Response[agentspb.DestroySandboxResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, "destroy")
	if !h.terminated {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(`sandbox lifecycle transition rejected: purge requires terminated state (was "running")`))
	}
	return connect.NewResponse(&agentspb.DestroySandboxResponse{}), nil
}

func (h *destroyHandler) TerminateSandbox(context.Context, *connect.Request[agentspb.TerminateSandboxRequest]) (*connect.Response[agentspb.TerminateSandboxResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, "terminate")
	h.terminated = true
	return connect.NewResponse(&agentspb.TerminateSandboxResponse{Success: true}), nil
}

func runDestroy(t *testing.T, handler *destroyHandler, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_KEY", "test-api-key")
	t.Setenv("EVS_TENANT_ID", "tenant-1")
	path, h := agentsconnect.NewAgentsServiceHandler(handler)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("EVS_API_URL", server.URL)

	out := &bytes.Buffer{}
	cmd := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(cmd)
	cmd.AddCommand(sandbox.New())
	cmd.SetArgs(append([]string{"sandbox"}, args...))
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	err := cmd.Execute()
	return out.String(), err
}

func TestDestroyTerminatesARunningSandboxFirst(t *testing.T) {
	handler := &destroyHandler{}
	out, err := runDestroy(t, handler, "destroy", "sbx-1", "--yes")
	if err != nil {
		t.Fatalf("destroy failed: %v\n%s", err, out)
	}
	got := strings.Join(handler.calls, ",")
	if got != "destroy,terminate,destroy" {
		t.Fatalf("calls = %s, want destroy,terminate,destroy", got)
	}
}

func TestDestroyAsksForConfirmation(t *testing.T) {
	handler := &destroyHandler{}
	_, err := runDestroy(t, handler, "destroy", "sbx-1")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("destroy without confirmation = %v, want a refusal naming --yes", err)
	}
	if len(handler.calls) != 0 {
		t.Fatalf("destroy reached the server without confirmation: %v", handler.calls)
	}
}
