package v1

import (
	"context"
	"regexp"
	"testing"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/jmoiron/sqlx"
)

type gitImportTestBackend struct{ namedCatalogBackend }

func (gitImportTestBackend) RunnerCapabilities() sandbox.RunnerCapabilities {
	return sandbox.RunnerCapabilities{Features: sandbox.RunnerFeatures{GitImport: true}}
}

func TestUpdateAgentRejectsForeignGitHubInstallation(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// This fixture checks installation ownership only. Do not start the
	// legacy reaper while installing the mock database.
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")
	manager := sandbox.NewManager(gitImportTestBackend{namedCatalogBackend{name: "docker"}}, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { _ = manager.DestroyAll(context.Background()) })
	manager.SetDBForTest(sqlx.NewDb(db, "sqlmock"))

	const query = "WHERE installation_id = $1 AND tenant_id = $2 AND status = 'active'"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(int64(42), ownerTenant).
		WillReturnRows(sqlmock.NewRows(ghInstallationColumns))

	server := &Server{sandboxMgr: manager}
	commands := &recordingCommandBus{}
	installation := int64(42)
	_, err = server.UpdateAgent(agentMutationContext(ownerTenant, commands), connect.NewRequest(&agentspb.UpdateAgentRequest{
		Id: "agent-1", TenantId: ghOrgB,
		SandboxConfig: &agentspb.AgentSandboxConfig{GitRepoUrl: strPtr("acme/source"), GitInstallationId: &installation},
	}))
	if connect.CodeOf(err) != connect.CodePermissionDenied || commands.dispatched != 0 {
		t.Fatalf("foreign installation update: %v, commands dispatched = %d", err, commands.dispatched)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
