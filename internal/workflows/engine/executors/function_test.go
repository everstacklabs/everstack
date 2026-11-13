package executors

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

const workflowFunctionID = "44444444-4444-4444-8444-444444444444"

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
	called             bool
	configTimeout      time.Duration
	executionTimeout   time.Duration
	deadlineRemaining  time.Duration
	deadlineConfigured bool
}

func (*workflowCodeExecutor) Mode() executor.ExecutionMode { return executor.ModeIsolated }
func (e *workflowCodeExecutor) Execute(ctx context.Context, execCtx *executor.ExecutionContext, config *executor.FunctionConfig, args map[string]interface{}) (*executor.ToolResult, error) {
	e.called = true
	e.configTimeout = time.Duration(config.TimeoutMs) * time.Millisecond
	e.executionTimeout = execCtx.Timeout
	deadline, ok := ctx.Deadline()
	e.deadlineConfigured = ok
	if ok {
		e.deadlineRemaining = time.Until(deadline)
	}
	if execCtx.TenantID != "tenant-a" || config.ID != workflowFunctionID || config.MaxRetries != 0 || args["input"] != "hello" {
		return &executor.ToolResult{Success: false, Error: "unexpected invocation"}, nil
	}
	return &executor.ToolResult{Success: true, Content: "done"}, nil
}

func TestWorkflowFunctionDispatchesCodeThroughInvoker(t *testing.T) {
	fn := &functionsquery.FunctionReadModel{
		ID: workflowFunctionID, TenantID: "tenant-a", Name: "code", Mode: "isolated", Enabled: true,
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
		"functionId":        workflowFunctionID,
		"parameterMappings": map[string]interface{}{"input": "hello"},
	}}
	ctx := contextkeys.WithTenantID(context.Background(), "tenant-a")
	result := wfExecutor.Execute(ctx, node, ec)
	if result.Error != nil || !codeExecutor.called || result.Output["result"] != "done" {
		t.Fatalf("result = %+v, called = %v", result, codeExecutor.called)
	}
}

func TestWorkflowFunctionForwardsExactNodeTimeout(t *testing.T) {
	fn := &functionsquery.FunctionReadModel{
		ID: workflowFunctionID, TenantID: "tenant-a", Name: "code", Mode: "isolated", Enabled: true,
		Runtime: sql.NullString{String: "nodejs20", Valid: true}, Code: sql.NullString{String: "export default () => 'done'", Valid: true},
		TimeoutMs: 5000, MemoryMB: 512,
	}
	codeExecutor := &workflowCodeExecutor{}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(codeExecutor)
	fnInvoker := functioninvoker.New(nil, registry, functioninvoker.Config{
		Lookup: &workflowFunctionLookup{fn: fn}, TimeoutOverhead: 10 * time.Second,
	})
	wfExecutor := &FunctionExecutor{Invoker: fnInvoker}
	ec := engine.NewExecutionContext()
	ec.TenantID = "tenant-a"
	ec.ExecutionID = "workflow-execution"
	node := &engine.GraphNode{Config: map[string]interface{}{
		"functionId": workflowFunctionID,
		"timeoutMs":  125,
		"parameterMappings": map[string]interface{}{
			"input": "hello",
		},
	}}
	ctx := contextkeys.WithTenantID(context.Background(), "tenant-a")
	result := wfExecutor.Execute(ctx, node, ec)
	if result.Error != nil {
		t.Fatalf("result = %+v", result)
	}
	want := 125 * time.Millisecond
	if codeExecutor.configTimeout != want || codeExecutor.executionTimeout != want {
		t.Fatalf("timeouts: config=%v execution=%v", codeExecutor.configTimeout, codeExecutor.executionTimeout)
	}
	if !codeExecutor.deadlineConfigured || codeExecutor.deadlineRemaining <= 0 || codeExecutor.deadlineRemaining > want {
		t.Fatalf("deadline remaining = %v, configured = %v", codeExecutor.deadlineRemaining, codeExecutor.deadlineConfigured)
	}
}

func TestWorkflowFunctionMissingTenantFailsClosed(t *testing.T) {
	wfExecutor := &FunctionExecutor{}
	ec := engine.NewExecutionContext()
	ec.TenantID = "tenant-a"
	result := wfExecutor.Execute(context.Background(), &engine.GraphNode{Config: map[string]interface{}{"functionId": workflowFunctionID}}, ec)
	if result.Error == nil {
		t.Fatal("missing tenant was admitted")
	}
}
