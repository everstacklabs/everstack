package v1

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func TestCreateSandboxRejectsUnknownCodingAgent(t *testing.T) {
	s := &Server{sandboxMgr: &sandbox.SandboxManager{}}
	_, err := s.CreateSandbox(verifiedTenantCtx("tenant-a"), connect.NewRequest(&agentspb.CreateSandboxRequest{
		Name:        "agent-box",
		CodingAgent: "definitely-not-an-agent",
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "unknown coding agent") {
		t.Fatalf("CreateSandbox error = %v, want unknown coding agent InvalidArgument", err)
	}
}

func TestCreateSandboxAcceptsKnownCodingAgent(t *testing.T) {
	s := &Server{sandboxMgr: &sandbox.SandboxManager{}}
	_, err := s.CreateSandbox(verifiedTenantCtx("tenant-a"), connect.NewRequest(&agentspb.CreateSandboxRequest{
		Name:        "agent-box",
		CodingAgent: "Claude",
	}))
	// The bare manager cannot provision, so the call fails later; it must
	// not fail on the coding agent.
	if connect.CodeOf(err) == connect.CodeInvalidArgument {
		t.Fatalf("CreateSandbox rejected a known coding agent: %v", err)
	}
}

func TestListSandboxTemplatesIncludesCodingAgents(t *testing.T) {
	s := &Server{}
	resp, err := s.ListSandboxTemplates(context.Background(), connect.NewRequest(&agentspb.ListSandboxTemplatesRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	agents := resp.Msg.GetCodingAgents()
	if len(agents) != len(sandbox.CodingAgentCatalog) {
		t.Fatalf("got %d coding agents, want %d", len(agents), len(sandbox.CodingAgentCatalog))
	}
	if agents[0].GetId() != "claude" || agents[0].GetCommand() != "claude" || agents[0].GetLoginHint() == "" {
		t.Fatalf("first agent = %+v", agents[0])
	}
}
