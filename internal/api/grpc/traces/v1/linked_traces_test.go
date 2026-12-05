package v1

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/query"
	traceshandler "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
)

type linkedTracesHandler struct {
	received *traceshandler.ListTracesQuery
}

func (*linkedTracesHandler) QueryType() string { return "ListTraces" }

func (h *linkedTracesHandler) Handle(_ context.Context, q query.Query) (interface{}, error) {
	h.received = q.(*traceshandler.ListTracesQuery)
	return []query.TraceReadModel{}, nil
}

func TestListRichTracesForwardsSessionAndUserMembershipFilters(t *testing.T) {
	bus := query.NewQueryBus()
	handler := &linkedTracesHandler{}
	bus.RegisterHandler(handler)
	ctx := cqrs.WithSystem(context.Background(), &cqrs.System{QueryBus: bus})
	session, user := "session", "user"
	_, err := (&Server{}).ListRichTraces(ctx, connect.NewRequest(&tracespb.ListRichTracesRequest{
		SessionId: &session, UserId: &user, Limit: 2, Offset: 4,
	}))
	if err != nil {
		t.Fatal(err)
	}
	q := handler.received
	if q == nil || q.FilterSessionID != session || q.FilterUserID != user || q.Limit != 2 || q.Offset != 4 {
		t.Fatalf("membership query = %+v", q)
	}
}
