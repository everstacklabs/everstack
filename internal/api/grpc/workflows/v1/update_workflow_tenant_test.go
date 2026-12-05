package v1

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/query"
	workflowsquery "github.com/everstacklabs/everstack/internal/query/handlers/workflows"
	workflowspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/workflows/v1"
)

// ownerQueryBus answers the by-id lookup only for the tenant that owns the workflow.
type ownerQueryBus struct{ owner string }

func (b *ownerQueryBus) Execute(_ context.Context, q query.Query) (interface{}, error) {
	lookup, ok := q.(*workflowsquery.GetWorkflowByIDQuery)
	if !ok || lookup.TenantID != b.owner {
		return &query.Response{}, nil
	}
	return &query.Response{Data: &workflowsquery.WorkflowReadModel{ID: lookup.ID, TenantID: lookup.TenantID}}, nil
}

func (*ownerQueryBus) RegisterHandler(query.QueryHandler) {}

type countingCommandBus struct{ dispatched int }

func (b *countingCommandBus) Dispatch(context.Context, commands.Command) error {
	b.dispatched++
	return nil
}

func (*countingCommandBus) RegisterHandler(commands.CommandHandler) {}

func updateAs(t *testing.T, tenantID string) (*countingCommandBus, error) {
	t.Helper()
	bus := &countingCommandBus{}
	ctx := cqrs.WithSystem(contextkeys.WithTenantID(context.Background(), tenantID),
		&cqrs.System{CommandBus: bus, QueryBus: &ownerQueryBus{owner: "tenant-a"}})
	name := "renamed"
	_, err := (&Server{}).UpdateWorkflow(ctx, connect.NewRequest(&workflowspb.UpdateWorkflowRequest{
		Id:   "wf-1",
		Name: &name,
	}))
	return bus, err
}

// An id that belongs to another tenant must be refused before anything is dispatched.
func TestUpdateWorkflowRefusesAnotherTenantsWorkflow(t *testing.T) {
	bus, err := updateAs(t, "tenant-b")
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("error = %v, want NotFound", err)
	}
	if bus.dispatched != 0 {
		t.Fatalf("dispatched %d commands for a workflow the caller does not own", bus.dispatched)
	}
}

func TestUpdateWorkflowDispatchesForOwner(t *testing.T) {
	bus, err := updateAs(t, "tenant-a")
	if err != nil {
		t.Fatalf("UpdateWorkflow: %v", err)
	}
	if bus.dispatched != 1 {
		t.Fatalf("dispatched = %d, want 1", bus.dispatched)
	}
}

func TestDeleteWorkflowRefusesAnotherTenantsWorkflow(t *testing.T) {
	for tenant, wantDispatched := range map[string]int{"tenant-b": 0, "tenant-a": 1} {
		bus := &countingCommandBus{}
		ctx := cqrs.WithSystem(contextkeys.WithTenantID(context.Background(), tenant),
			&cqrs.System{CommandBus: bus, QueryBus: &ownerQueryBus{owner: "tenant-a"}})
		_, err := (&Server{}).DeleteWorkflow(ctx, connect.NewRequest(&workflowspb.DeleteWorkflowRequest{Id: "wf-1"}))
		if tenant == "tenant-b" && connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("%s: error = %v, want NotFound", tenant, err)
		}
		if tenant == "tenant-a" && err != nil {
			t.Fatalf("%s: %v", tenant, err)
		}
		if bus.dispatched != wantDispatched {
			t.Fatalf("%s: dispatched = %d, want %d", tenant, bus.dispatched, wantDispatched)
		}
	}
}
