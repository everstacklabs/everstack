package v1

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

type delayedAgentQueryBus struct {
	calls   int
	readyAt int
}

func (b *delayedAgentQueryBus) Execute(_ context.Context, q query.Query) (interface{}, error) {
	lookup, ok := q.(*agentsquery.GetAgentByIDQuery)
	if !ok || lookup.TenantID != "tenant-a" {
		return &query.Response{}, nil
	}
	b.calls++
	if b.readyAt > 0 && b.calls >= b.readyAt {
		return &query.Response{Data: &agentsquery.AgentDefinitionReadModel{ID: lookup.ID, TenantID: lookup.TenantID}}, nil
	}
	return &query.Response{}, nil
}

func (*delayedAgentQueryBus) RegisterHandler(query.QueryHandler) {}

func TestCreateAgentWaitsForReadableProjection(t *testing.T) {
	queries := &delayedAgentQueryBus{readyAt: 6}
	commands := &recordingCommandBus{}
	ctx := cqrs.WithSystem(verifiedTenantCtx("tenant-a"), &cqrs.System{CommandBus: commands, QueryBus: queries})
	response, err := (&Server{}).CreateAgent(ctx, connect.NewRequest(&agentspb.CreateAgentRequest{
		Name:  "waited-agent",
		Model: "test-model",
	}))
	if err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	if response.Msg.GetAgent() == nil || commands.dispatched != 1 || queries.calls < queries.readyAt {
		t.Fatalf("agent = %+v, dispatches = %d, query calls = %d", response.Msg.GetAgent(), commands.dispatched, queries.calls)
	}
}

func TestWaitForCreatedAgentStopsOnContextCancellation(t *testing.T) {
	queries := &delayedAgentQueryBus{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	_, err := (&Server{}).waitForCreatedAgent(ctx, &cqrs.System{QueryBus: queries}, "agent-1", "tenant-a")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("cancellation took %s", elapsed)
	}
}
