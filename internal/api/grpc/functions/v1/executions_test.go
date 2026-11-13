package v1

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	querypkg "github.com/everstacklabs/everstack/internal/query"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	functionspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
)

type stubFunctionInvoker struct {
	result  *functioninvoker.Result
	err     error
	request functioninvoker.Request
}

func (s *stubFunctionInvoker) Invoke(_ context.Context, request functioninvoker.Request) (*functioninvoker.Result, error) {
	s.request = request
	return s.result, s.err
}

func TestInvokeFunctionMapsTypedErrors(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantCode    connect.Code
		wantMessage string
	}{
		{name: "not found", err: functioninvoker.ErrFunctionNotFound, wantCode: connect.CodeNotFound},
		{name: "disabled", err: functioninvoker.ErrFunctionDisabled, wantCode: connect.CodeFailedPrecondition},
		{name: "input too large", err: &functioninvoker.InputTooLargeError{Size: functioninvoker.MaxInputBytes + 1, Limit: functioninvoker.MaxInputBytes}, wantCode: connect.CodeInvalidArgument},
		{name: "concurrency", err: &functioninvoker.ConcurrencyLimitError{Limit: 20}, wantCode: connect.CodeResourceExhausted},
		{name: "environment capacity", err: functioninvoker.ErrEnvironmentCapacity, wantCode: connect.CodeResourceExhausted},
		{
			name:        "code backend unavailable",
			err:         &functioninvoker.NoExecutorError{Mode: executor.ModeIsolated},
			wantCode:    connect.CodeFailedPrecondition,
			wantMessage: "Code functions are unavailable because no sandbox backend is configured.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			invoker := &stubFunctionInvoker{err: test.err}
			server := CreateServerWithContext(context.Background(), invoker)
			ctx := contextkeys.WithTenantID(context.Background(), "tenant-a")
			_, err := server.InvokeFunction(ctx, connect.NewRequest(&functionspb.InvokeFunctionRequest{Id: "fn-a"}))
			if got := connect.CodeOf(err); got != test.wantCode {
				t.Fatalf("InvokeFunction() code = %v, want %v (err = %v)", got, test.wantCode, err)
			}
			if test.wantMessage != "" && !strings.Contains(err.Error(), test.wantMessage) {
				t.Fatalf("InvokeFunction() error = %q, want message %q", err, test.wantMessage)
			}
			if invoker.request.TenantID != "tenant-a" || invoker.request.Source != functioninvoker.SourceAPI {
				t.Fatalf("request = %+v", invoker.request)
			}
		})
	}
}

func TestInvokeFunctionReturnsExecutionFailureAsResponse(t *testing.T) {
	invoker := &stubFunctionInvoker{result: &functioninvoker.Result{
		ExecutionID:  "exec-a",
		ToolResult:   &executor.ToolResult{Success: false, Error: "/gateway/private/key=secret"},
		ErrorType:    "runtime",
		ErrorMessage: "/gateway/private/key=secret",
		DurationMs:   42,
	}}
	server := CreateServerWithContext(context.Background(), invoker)
	ctx := contextkeys.WithTenantID(context.Background(), "tenant-a")
	response, err := server.InvokeFunction(ctx, connect.NewRequest(&functionspb.InvokeFunctionRequest{Id: "fn-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if response.Msg.GetSuccess() || response.Msg.GetExecutionId() != "exec-a" || response.Msg.GetErrorType() != "runtime" || response.Msg.GetDurationMs() != 42 {
		t.Fatalf("response = %+v", response.Msg)
	}
	if got := response.Msg.GetError(); got != "function execution failed" {
		t.Fatalf("error = %q", got)
	}
	if strings.Contains(response.Msg.GetError(), "gateway") || strings.Contains(response.Msg.GetError(), "secret") {
		t.Fatalf("private execution error leaked: %q", response.Msg.GetError())
	}
}

func TestInvokeFunctionRequiresTenant(t *testing.T) {
	invoker := &stubFunctionInvoker{}
	server := CreateServerWithContext(context.Background(), invoker)
	_, err := server.InvokeFunction(context.Background(), connect.NewRequest(&functionspb.InvokeFunctionRequest{Id: "fn-a"}))
	if got := connect.CodeOf(err); got != connect.CodePermissionDenied {
		t.Fatalf("InvokeFunction() code = %v, want %v", got, connect.CodePermissionDenied)
	}
	if invoker.request.TenantID != "" {
		t.Fatal("invoker was called without a tenant")
	}
}

type ownedFunctionHandler struct {
	function *functionsquery.FunctionReadModel
	tenantID string
	calls    int
}

func (h *ownedFunctionHandler) QueryType() string { return "GetFunctionByID" }

func (h *ownedFunctionHandler) Handle(_ context.Context, raw querypkg.Query) (interface{}, error) {
	h.calls++
	query := raw.(*functionsquery.GetFunctionByIDQuery)
	h.tenantID = query.TenantID
	if h.function == nil {
		return nil, nil
	}
	return h.function, nil
}

type listExecutionsHandler struct {
	result   *functionsquery.ListFunctionExecutionsResult
	tenantID string
	pageSize int
	calls    int
}

func (h *listExecutionsHandler) QueryType() string { return "ListFunctionExecutions" }

func (h *listExecutionsHandler) Handle(_ context.Context, raw querypkg.Query) (interface{}, error) {
	h.calls++
	query := raw.(*functionsquery.ListFunctionExecutionsQuery)
	h.tenantID = query.TenantID
	h.pageSize = query.PageSize
	return h.result, nil
}

type getExecutionHandler struct {
	result   *functionsquery.FunctionExecutionReadModel
	tenantID string
	calls    int
}

func (h *getExecutionHandler) QueryType() string { return "GetFunctionExecution" }

func (h *getExecutionHandler) Handle(_ context.Context, raw querypkg.Query) (interface{}, error) {
	h.calls++
	query := raw.(*functionsquery.GetFunctionExecutionQuery)
	h.tenantID = query.TenantID
	if h.result == nil {
		return nil, nil
	}
	return h.result, nil
}

func executionQueryContext(tenantID string, handlers ...querypkg.QueryHandler) context.Context {
	queryBus := querypkg.NewQueryBus()
	for _, handler := range handlers {
		queryBus.RegisterHandler(handler)
	}
	ctx := contextkeys.WithTenantID(context.Background(), tenantID)
	return cqrs.WithSystem(ctx, &cqrs.System{QueryBus: queryBus})
}

func TestListFunctionExecutionsRequiresOwnedFunction(t *testing.T) {
	owned := &ownedFunctionHandler{}
	listed := &listExecutionsHandler{result: &functionsquery.ListFunctionExecutionsResult{}}
	ctx := executionQueryContext("tenant-a", owned, listed)
	_, err := CreateServer().ListFunctionExecutions(ctx, connect.NewRequest(&functionspb.ListFunctionExecutionsRequest{FunctionId: "fn-b"}))
	if got := connect.CodeOf(err); got != connect.CodeNotFound {
		t.Fatalf("ListFunctionExecutions() code = %v, want %v", got, connect.CodeNotFound)
	}
	if owned.tenantID != "tenant-a" || listed.calls != 0 {
		t.Fatalf("owned tenant = %q, list calls = %d", owned.tenantID, listed.calls)
	}
}

func TestListFunctionExecutionsIsTenantScopedAndClampsPageSize(t *testing.T) {
	startedAt := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	owned := &ownedFunctionHandler{function: &functionsquery.FunctionReadModel{ID: "fn-a", TenantID: "tenant-a"}}
	listed := &listExecutionsHandler{result: &functionsquery.ListFunctionExecutionsResult{Executions: []functionsquery.FunctionExecutionReadModel{{
		ID: "exec-a", FunctionID: "fn-a", TenantID: "tenant-a", Mode: "isolated", StartedAt: startedAt, Success: true,
	}}}}
	ctx := executionQueryContext("tenant-a", owned, listed)
	response, err := CreateServer().ListFunctionExecutions(ctx, connect.NewRequest(&functionspb.ListFunctionExecutionsRequest{FunctionId: "fn-a", PageSize: 999}))
	if err != nil {
		t.Fatal(err)
	}
	if listed.tenantID != "tenant-a" || listed.pageSize != 200 {
		t.Fatalf("tenant = %q, page size = %d", listed.tenantID, listed.pageSize)
	}
	if len(response.Msg.GetExecutions()) != 1 || response.Msg.GetExecutions()[0].GetId() != "exec-a" {
		t.Fatalf("response = %+v", response.Msg)
	}
}

func TestGetFunctionExecutionHidesOtherTenant(t *testing.T) {
	getExecution := &getExecutionHandler{}
	ctx := executionQueryContext("tenant-a", getExecution)
	_, err := CreateServer().GetFunctionExecution(ctx, connect.NewRequest(&functionspb.GetFunctionExecutionRequest{Id: "exec-b"}))
	if got := connect.CodeOf(err); got != connect.CodeNotFound {
		t.Fatalf("GetFunctionExecution() code = %v, want %v", got, connect.CodeNotFound)
	}
	if getExecution.tenantID != "tenant-a" || getExecution.calls != 1 {
		t.Fatalf("tenant = %q, calls = %d", getExecution.tenantID, getExecution.calls)
	}
}

func TestGetFunctionExecutionReturnsOwnedExecution(t *testing.T) {
	getExecution := &getExecutionHandler{result: &functionsquery.FunctionExecutionReadModel{
		ID: "exec-a", FunctionID: "fn-a", TenantID: "tenant-a", Mode: "webhook", StartedAt: time.Now().UTC(), Success: true,
	}}
	ctx := executionQueryContext("tenant-a", getExecution)
	response, err := CreateServer().GetFunctionExecution(ctx, connect.NewRequest(&functionspb.GetFunctionExecutionRequest{Id: "exec-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if response.Msg.GetId() != "exec-a" || response.Msg.GetFunctionId() != "fn-a" {
		t.Fatalf("response = %+v", response.Msg)
	}
}
