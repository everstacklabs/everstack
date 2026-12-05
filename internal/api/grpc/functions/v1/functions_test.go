package v1

import (
	"context"
	"database/sql"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/commands"
	functionscmd "github.com/everstacklabs/everstack/internal/commands/handlers/functions"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	querypkg "github.com/everstacklabs/everstack/internal/query"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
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

func TestFunctionMutationRetirementHooksUseEffectiveSettings(t *testing.T) {
	current := &functionsquery.FunctionReadModel{
		ID: functionAID, TenantID: "tenant-1", Name: "fn", Mode: "isolated", Enabled: true,
		Runtime: sql.NullString{String: "python3", Valid: true}, Code: sql.NullString{String: "pass", Valid: true},
		NetworkMode: sql.NullString{String: "whitelist", Valid: true}, AllowedHosts: []string{"pypi.org"},
	}
	queryBus := querypkg.NewQueryBus()
	queryBus.RegisterHandler(&ownedFunctionHandler{function: current})
	commandBus := commands.NewCommandBus(nil, nil)
	commandBus.RegisterHandler(functionscmd.NewFunctionsCommandHandler())
	ctx := contextkeys.WithTenantID(context.Background(), "tenant-1")
	ctx = cqrs.WithSystem(ctx, &cqrs.System{CommandBus: commandBus, QueryBus: queryBus})
	invoker := &stubFunctionInvoker{}
	server := CreateServerWithContext(ctx, invoker)

	if _, err := server.UpdateFunction(ctx, connect.NewRequest(&functionspb.UpdateFunctionRequest{
		Id: functionAID, Name: stringPointer("renamed"),
	})); err != nil {
		t.Fatalf("metadata update: %v", err)
	}
	if invoker.retired != 0 || invoker.disabledRetired != 0 {
		t.Fatalf("metadata update retire counts = %d, %d", invoker.retired, invoker.disabledRetired)
	}

	if _, err := server.UpdateFunction(ctx, connect.NewRequest(&functionspb.UpdateFunctionRequest{
		Id: functionAID, Isolated: &functionspb.IsolatedConfig{Runtime: "python3", Code: "pass"},
	})); err != nil {
		t.Fatalf("partial isolated update: %v", err)
	}
	if invoker.retired != 0 {
		t.Fatalf("partial network update retired %d environments", invoker.retired)
	}

	if _, err := server.UpdateFunction(ctx, connect.NewRequest(&functionspb.UpdateFunctionRequest{
		Id: functionAID, Isolated: &functionspb.IsolatedConfig{Runtime: "python3", Code: "pass", NetworkMode: "deny"},
	})); err != nil {
		t.Fatalf("network reset update: %v", err)
	}
	if invoker.retired != 1 {
		t.Fatalf("network reset retire count = %d, want 1", invoker.retired)
	}

	if _, err := server.UpdateFunction(ctx, connect.NewRequest(&functionspb.UpdateFunctionRequest{
		Id: functionAID, Enabled: boolPointer(false),
	})); err != nil {
		t.Fatalf("disable update: %v", err)
	}
	if invoker.disabledRetired != 1 {
		t.Fatalf("disable retire count = %d, want 1", invoker.disabledRetired)
	}

	if _, err := server.DeleteFunction(ctx, connect.NewRequest(&functionspb.DeleteFunctionRequest{Id: functionAID})); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if invoker.disabledRetired != 2 {
		t.Fatalf("delete retire count = %d, want 2", invoker.disabledRetired)
	}
}
