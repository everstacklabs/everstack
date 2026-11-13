package executors

import (
	"context"
	"database/sql"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type workflowFunctionLookup struct {
	fn *functionsquery.FunctionReadModel
}

func (l *workflowFunctionLookup) GetFunctionByID(_ context.Context, id, tenant string) (*functionsquery.FunctionReadModel, error) {
	if l.fn.ID == id && l.fn.TenantID == tenant {
		return l.fn, nil
	}
	return nil, sql.ErrNoRows
}

func (*workflowFunctionLookup) GetFunctionByName(context.Context, string, string, bool) (*functionsquery.FunctionReadModel, error) {
	return nil, sql.ErrNoRows
}

func (*workflowFunctionLookup) ListEnabledFunctionNames(context.Context, string, bool) ([]string, error) {
	return nil, nil
}

type workflowCodeExecutor struct {
	called bool
}

func (*workflowCodeExecutor) Mode() executor.ExecutionMode { return executor.ModeIsolated }
func (e *workflowCodeExecutor) Execute(_ context.Context, execCtx *executor.ExecutionContext, config *executor.FunctionConfig, args map[string]interface{}) (*executor.ToolResult, error) {
	e.called = true
	if execCtx.TenantID != "tenant-a" || config.ID != "fn-code" || config.MaxRetries != 0 || args["input"] != "hello" {
		return &executor.ToolResult{Success: false, Error: "unexpected invocation"}, nil
	}
	return &executor.ToolResult{Success: true, Content: "done"}, nil
}

func TestWorkflowFunctionDispatchesCodeThroughInvoker(t *testing.T) {
	fn := &functionsquery.FunctionReadModel{
		ID: "fn-code", TenantID: "tenant-a", Name: "code", Mode: "isolated", Enabled: true,
		Runtime: sql.NullString{String: "nodejs20", Valid: true}, Code: sql.NullString{String: "export default () => 'done'", Valid: true},
		TimeoutMs: 1000, MemoryMB: 512, MaxRetries: 3,
	}
	codeExecutor := &workflowCodeExecutor{}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(codeExecutor)
	fnInvoker := functioninvoker.New(nil, registry, functioninvoker.Config{Lookup: &workflowFunctionLookup{fn: fn}})
	wfExecutor := &FunctionExecutor{Invoker: fnInvoker}
	ec := engine.NewExecutionContext()
	ec.TenantID = "tenant-a"
	ec.ExecutionID = "workflow-execution"
	ec.Messages = nil
	node := &engine.GraphNode{Config: map[string]interface{}{
		"functionId":        "fn-code",
		"parameterMappings": map[string]interface{}{"input": "hello"},
	}}
	ctx := contextkeys.WithTenantID(context.Background(), "tenant-a")
	result := wfExecutor.Execute(ctx, node, ec)
	if result.Error != nil || !codeExecutor.called || result.Output["result"] != "done" {
		t.Fatalf("result = %+v, called = %v", result, codeExecutor.called)
	}
}

func TestWorkflowFunctionMissingTenantFailsClosed(t *testing.T) {
	wfExecutor := &FunctionExecutor{}
	ec := engine.NewExecutionContext()
	ec.TenantID = "tenant-a"
	result := wfExecutor.Execute(context.Background(), &engine.GraphNode{Config: map[string]interface{}{"functionId": "fn-code"}}, ec)
	if result.Error == nil {
		t.Fatal("missing tenant was admitted")
	}
}
