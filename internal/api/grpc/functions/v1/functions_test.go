package v1

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	querypkg "github.com/everstacklabs/everstack/internal/query"
	functionspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
)

type missingFunctionQueryHandler struct{}

func (missingFunctionQueryHandler) QueryType() string { return "GetFunctionByName" }

func (missingFunctionQueryHandler) Handle(context.Context, querypkg.Query) (interface{}, error) {
	return nil, nil
}

type missingFunctionByIDQueryHandler struct {
	calls int
}

type mutableIsolationState struct {
	available bool
	backend   string
	target    string
}

func (s *mutableIsolationState) HasIsolationBackend() bool { return s.available }
func (s *mutableIsolationState) IsolationBackendName() (string, string) {
	return s.backend, s.target
}

func (*missingFunctionByIDQueryHandler) QueryType() string { return "GetFunctionByID" }

func (h *missingFunctionByIDQueryHandler) Handle(context.Context, querypkg.Query) (interface{}, error) {
	h.calls++
	return nil, nil
}

func functionQueryContext(handlers ...querypkg.QueryHandler) context.Context {
	queryBus := querypkg.NewQueryBus()
	for _, handler := range handlers {
		queryBus.RegisterHandler(handler)
	}
	ctx := contextkeys.WithTenantID(context.Background(), "tenant-1")
	return cqrs.WithSystem(ctx, &cqrs.System{QueryBus: queryBus})
}

func TestGetFunctionByNameReturnsNotFoundForMissingFunction(t *testing.T) {
	ctx := functionQueryContext(missingFunctionQueryHandler{})

	_, err := CreateServer().GetFunctionByName(ctx, connect.NewRequest(&functionspb.GetFunctionByNameRequest{
		Name: "web_search",
	}))
	if got := connect.CodeOf(err); got != connect.CodeNotFound {
		t.Fatalf("GetFunctionByName() code = %v, want %v (err = %v)", got, connect.CodeNotFound, err)
	}
}

func TestGetFunctionReturnsNotFoundForMissingFunction(t *testing.T) {
	handler := &missingFunctionByIDQueryHandler{}
	ctx := functionQueryContext(handler)

	_, err := CreateServer().GetFunction(ctx, connect.NewRequest(&functionspb.GetFunctionRequest{
		Id: "function-1",
	}))
	if got := connect.CodeOf(err); got != connect.CodeNotFound {
		t.Fatalf("GetFunction() code = %v, want %v (err = %v)", got, connect.CodeNotFound, err)
	}
	if handler.calls != 0 {
		t.Fatalf("query handler called %d times for malformed id", handler.calls)
	}
}

func TestGetIsolationStatusReadsLiveBackendState(t *testing.T) {
	state := &mutableIsolationState{backend: "sandbox", target: "kubernetes"}
	ctx := context.WithValue(context.Background(), contextkeys.IsolationAvailable, state)
	server := CreateServerWithContext(ctx)

	before, err := server.GetIsolationStatus(context.Background(), connect.NewRequest(&functionspb.GetIsolationStatusRequest{}))
	if err != nil {
		t.Fatalf("status before binding: %v", err)
	}
	if before.Msg.GetAvailable() {
		t.Fatal("isolation reported available before binding")
	}

	state.available = true
	after, err := server.GetIsolationStatus(context.Background(), connect.NewRequest(&functionspb.GetIsolationStatusRequest{}))
	if err != nil {
		t.Fatalf("status after binding: %v", err)
	}
	if !after.Msg.GetAvailable() {
		t.Fatal("isolation reported unavailable after binding")
	}
	if got := after.Msg.GetMessage(); got != "Functions run on the sandbox backend (kubernetes)." {
		t.Fatalf("message = %q", got)
	}
}
