package v1

import (
	"context"
	"regexp"
	"testing"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/agents/trigger"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/jmoiron/sqlx"
)

type workflowTriggerOwnershipStore struct {
	triggerOwnershipStore
	workflowListCalls int
}

func (s *workflowTriggerOwnershipStore) ListTriggersByWorkflow(context.Context, string, string) ([]*trigger.Trigger, error) {
	s.workflowListCalls++
	return []*trigger.Trigger{{ID: "trigger-1", WorkflowID: "workflow-1"}}, nil
}

func workflowTriggerServer(t *testing.T, store trigger.Store) (*Server, sqlmock.Sqlmock) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	return &Server{db: sqlx.NewDb(raw, "sqlmock"), triggerStore: store}, mock
}

func TestCreateAgentTriggerRequiresOwnedWorkflow(t *testing.T) {
	store := &workflowTriggerOwnershipStore{}
	s, mock := workflowTriggerServer(t, store)
	query := regexp.QuoteMeta(`SELECT id FROM workflows WHERE id = $1 AND tenant_id = $2`)
	mock.ExpectQuery(query).WithArgs("workflow-1", ownerTenant).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	_, err := s.CreateAgentTrigger(triggerOwnershipContext(ownerTenant), connect.NewRequest(&agentspb.CreateAgentTriggerRequest{
		AgentId: "agent-1", WorkflowId: "workflow-1", Name: "daily", TriggerType: "cron", CronExpression: "0 9 * * *",
	}))
	wantNotFound(t, "CreateAgentTrigger", err)
	if store.createCalls != 0 {
		t.Fatalf("create calls = %d", store.createCalls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestListWorkflowTriggersUsesTenantInOwnershipAndStoreQueries(t *testing.T) {
	store := &workflowTriggerOwnershipStore{}
	s, mock := workflowTriggerServer(t, store)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT id FROM workflows WHERE id = $1 AND tenant_id = $2`)).
		WithArgs("workflow-1", ownerTenant).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("workflow-1"))
	resp, err := s.ListWorkflowTriggers(triggerOwnershipContext(ownerTenant), connect.NewRequest(&agentspb.ListWorkflowTriggersRequest{WorkflowId: "workflow-1"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Msg.GetTriggers()) != 1 || resp.Msg.GetTriggers()[0].GetWorkflowId() != "workflow-1" {
		t.Fatalf("response = %+v", resp.Msg)
	}
	if store.workflowListCalls != 1 {
		t.Fatalf("workflow list calls = %d", store.workflowListCalls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
