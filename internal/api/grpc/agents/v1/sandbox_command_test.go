package v1

import (
	"context"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/mcp/serverprovider"
)

type mcpWriteOptIn struct{}

func (mcpWriteOptIn) MCPWriteToolsEnabled(context.Context, string) (bool, error) { return true, nil }

func TestMCPSandboxServicesRejectForeignIDs(t *testing.T) {
	s, backend, ctx := newSandboxOperationServer("other-tenant")
	store := &triggerOwnershipStore{}
	s.triggerStore = store
	p := serverprovider.New(serverprovider.Deps{Sandboxes: s, AgentCommands: s, WriteTools: mcpWriteOptIn{}})
	// Exercise the real services through MCP. GetSandboxInstance must reject
	// before StopSandbox can enter its database-dependent lifecycle path.
	for _, name := range []string{"sandbox_exec", "sandbox_stop"} {
		_, err := p.CallTool(contextkeys.WithAPIKeyID(ctx, "key-A"), "other-tenant", name, map[string]interface{}{"sandbox_id": "sandbox-1", "command": "echo hello"})
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("%s foreign id: %v", name, err)
		}
	}
	if backend.destroys != 0 {
		t.Fatal("foreign sandbox was stopped")
	}
	p = serverprovider.New(serverprovider.Deps{PublicBaseURL: "https://gateway.example", AgentCommands: s, WriteTools: mcpWriteOptIn{}})
	_, err := p.CallTool(contextkeys.WithAPIKeyID(triggerOwnershipContext("other-tenant"), "key-A"), "other-tenant", "trigger_create_webhook", map[string]interface{}{"agent_id": "agent-1"})
	if connect.CodeOf(err) != connect.CodeNotFound || store.createCalls != 0 {
		t.Fatalf("webhook foreign id: %v", err)
	}
}

type commandCaptureBackend struct {
	countingSandboxBackend
	request sandbox.ExecRequest
}

func (b *commandCaptureBackend) Exec(_ context.Context, _ string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	b.request = req
	return &sandbox.ExecResult{Stdout: "ok"}, nil
}
func TestExecuteSandboxCommandCapsOutput(t *testing.T) {
	backend := &commandCaptureBackend{}
	mgr := sandbox.NewManager(backend, sandbox.GlobalSandboxConfig{})
	mgr.SeedInstancesForTest(map[string]*sandbox.Instance{
		"sandbox-1": {ID: "sandbox-1", Status: sandbox.StatusRunning, LifecycleState: sandbox.LifecycleRunning, Config: sandbox.InstanceConfig{TenantID: ownerTenant, SessionID: manualSandboxSessionID}},
	})
	s := &Server{sandboxMgr: mgr}
	res, err := s.ExecuteSandboxCommand(sessionPrincipal(ownerTenant), "sandbox-1", "echo hello", time.Minute)
	if err != nil || res.Stdout != "ok" {
		t.Fatalf("exec: %v %+v", err, res)
	}
	if backend.request.MaxOutputBytes != 16*1024 || backend.request.Timeout != time.Minute || strings.Join(backend.request.Command, " ") != "sh -c echo hello" {
		t.Fatalf("request = %+v", backend.request)
	}
}
