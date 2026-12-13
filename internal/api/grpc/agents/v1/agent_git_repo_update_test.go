package v1

import (
	"context"
	"database/sql"
	"testing"

	"github.com/everstacklabs/everstack/internal/commands"
	agentscmd "github.com/everstacklabs/everstack/internal/commands/handlers/agents"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"

	"connectrpc.com/connect"
)

// linkedRepoAgentQueryBus returns agent-1 with a repository and branch
// already saved, cloned through installation (0 means anonymous).
type linkedRepoAgentQueryBus struct{ installation int64 }

func (b linkedRepoAgentQueryBus) Execute(_ context.Context, q query.Query) (interface{}, error) {
	lookup, ok := q.(*agentsquery.GetAgentByIDQuery)
	if !ok || lookup.ID != "agent-1" || lookup.TenantID != ownerTenant {
		return &query.Response{Data: nil}, nil
	}
	return &query.Response{Data: &agentsquery.AgentDefinitionReadModel{
		ID: lookup.ID, TenantID: lookup.TenantID,
		SandboxGitRepoURL:        sql.NullString{String: "https://github.com/acme/source", Valid: true},
		SandboxGitBranch:         sql.NullString{String: "main", Valid: true},
		SandboxGitInstallationID: sql.NullInt64{Int64: b.installation, Valid: true},
	}}, nil
}

func (linkedRepoAgentQueryBus) RegisterHandler(query.QueryHandler) {}

type capturingCommandBus struct{ last *agentscmd.UpdateAgentCommand }

func (b *capturingCommandBus) Dispatch(_ context.Context, cmd commands.Command) error {
	b.last, _ = cmd.(*agentscmd.UpdateAgentCommand)
	return nil
}

func (*capturingCommandBus) RegisterHandler(commands.CommandHandler) {}

func updateLinkedRepoAgent(t *testing.T, installation int64, sc *agentspb.AgentSandboxConfig) *agentscmd.UpdateAgentCommand {
	t.Helper()
	bus := &capturingCommandBus{}
	ctx := cqrs.WithSystem(sessionPrincipal(ownerTenant), &cqrs.System{QueryBus: linkedRepoAgentQueryBus{installation: installation}, CommandBus: bus})
	if _, err := (&Server{}).UpdateAgent(ctx, connect.NewRequest(&agentspb.UpdateAgentRequest{Id: "agent-1", SandboxConfig: sc})); err != nil {
		t.Fatalf("UpdateAgent: %v", err)
	}
	if bus.last == nil {
		t.Fatal("no update command dispatched")
	}
	return bus.last
}

func TestUpdateAgentRemovesRepository(t *testing.T) {
	cmd := updateLinkedRepoAgent(t, 42, &agentspb.AgentSandboxConfig{GitRepoUrl: strPtr("")})
	if cmd.SandboxGitRepoURL == nil || *cmd.SandboxGitRepoURL != "" {
		t.Fatalf("repository not cleared: %v", cmd.SandboxGitRepoURL)
	}
	if cmd.SandboxGitBranch == nil || *cmd.SandboxGitBranch != "" {
		t.Fatalf("branch not cleared with the repository: %v", cmd.SandboxGitBranch)
	}
	if cmd.SandboxGitInstallationID == nil || *cmd.SandboxGitInstallationID != 0 {
		t.Fatalf("installation not cleared with the repository: %v", cmd.SandboxGitInstallationID)
	}
}

func TestUpdateAgentRemovalIgnoresBranchAndInstallation(t *testing.T) {
	installation := int64(42)
	cmd := updateLinkedRepoAgent(t, 42, &agentspb.AgentSandboxConfig{GitRepoUrl: strPtr("  "), GitBranch: strPtr("dev"), GitInstallationId: &installation})
	if cmd.SandboxGitRepoURL == nil || *cmd.SandboxGitRepoURL != "" || *cmd.SandboxGitBranch != "" || *cmd.SandboxGitInstallationID != 0 {
		t.Fatalf("removal must clear repository, branch and installation: %v %v %v", cmd.SandboxGitRepoURL, cmd.SandboxGitBranch, cmd.SandboxGitInstallationID)
	}
}

func TestUpdateAgentOmittedGitFieldsKeepTheRepository(t *testing.T) {
	cmd := updateLinkedRepoAgent(t, 42, &agentspb.AgentSandboxConfig{Image: "python:3.12"})
	if cmd.SandboxGitRepoURL != nil || cmd.SandboxGitBranch != nil || cmd.SandboxGitInstallationID != nil {
		t.Fatalf("omitted git fields must keep the saved repository: %v %v %v", cmd.SandboxGitRepoURL, cmd.SandboxGitBranch, cmd.SandboxGitInstallationID)
	}
}

func TestUpdateAgentClearsBranchOnly(t *testing.T) {
	cmd := updateLinkedRepoAgent(t, 0, &agentspb.AgentSandboxConfig{GitBranch: strPtr("")})
	if cmd.SandboxGitRepoURL != nil || cmd.SandboxGitInstallationID != nil {
		t.Fatalf("branch change must leave repository and installation alone: %v %v", cmd.SandboxGitRepoURL, cmd.SandboxGitInstallationID)
	}
	if cmd.SandboxGitBranch == nil || *cmd.SandboxGitBranch != "" {
		t.Fatalf("branch not cleared: %v", cmd.SandboxGitBranch)
	}
}
