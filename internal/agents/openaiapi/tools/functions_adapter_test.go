package tools

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
)

const adapterFunctionID = "66666666-6666-4666-8666-666666666666"

type adapterFunctionLookup struct {
	fn *functionsquery.FunctionReadModel
}

func (l *adapterFunctionLookup) GetFunctionByID(_ context.Context, id, tenant string) (*functionsquery.FunctionReadModel, error) {
	if l.fn.ID == id && l.fn.TenantID == tenant {
		return l.fn, nil
	}
	return nil, sql.ErrNoRows
}

func (*adapterFunctionLookup) GetFunctionByName(context.Context, string, string, bool) (*functionsquery.FunctionReadModel, error) {
	return nil, sql.ErrNoRows
}

func (*adapterFunctionLookup) ListEnabledFunctionNames(context.Context, string, bool) ([]string, error) {
	return nil, nil
}

type adapterCodeExecutor struct {
	called bool
}

func (*adapterCodeExecutor) Mode() executor.ExecutionMode { return executor.ModeIsolated }
func (e *adapterCodeExecutor) Execute(_ context.Context, execCtx *executor.ExecutionContext, config *executor.FunctionConfig, args map[string]interface{}) (*executor.ToolResult, error) {
	e.called = true
	if execCtx.TenantID != "instance-a" || config.ID != adapterFunctionID || config.MaxRetries != 0 || args["value"] != "ok" {
		return &executor.ToolResult{Success: false, Error: "unexpected invocation"}, nil
	}
	return &executor.ToolResult{Success: true, Content: map[string]interface{}{"value": "ok"}}, nil
}

func TestFunctionAdapterDispatchesCodeThroughInvoker(t *testing.T) {
	fn := &functionsquery.FunctionReadModel{
		ID: adapterFunctionID, TenantID: "instance-a", Name: "code", Mode: "isolated", Enabled: true,
		Parameters: []byte(`{"type":"object"}`), TimeoutMs: 1000, MemoryMB: 512, MaxRetries: 3,
	}
	fn.Runtime = sql.NullString{String: "nodejs20", Valid: true}
	fn.Code = sql.NullString{String: "export default () => 'ok'", Valid: true}
	codeExecutor := &adapterCodeExecutor{}
	registry := executor.NewRegistry()
	registry.RegisterExecutor(codeExecutor)
	fnInvoker := functioninvoker.New(nil, registry, functioninvoker.Config{Lookup: &adapterFunctionLookup{fn: fn}})
	adapter, err := NewFunctionAdapter(fnInvoker)
	if err != nil {
		t.Fatal(err)
	}
	owner := Owner{OrganizationID: "org-a", InstanceID: "instance-a", PrincipalID: "user-a"}
	grant, err := adapter.ResolveFunction(context.Background(), owner, fn.ID, fn.Name)
	if err != nil {
		t.Fatal(err)
	}
	value, err := adapter.ExecuteFunction(context.Background(), owner, grant, map[string]any{"value": "ok"})
	if err != nil || !codeExecutor.called || value == nil {
		t.Fatalf("value = %#v, called = %v, err = %v", value, codeExecutor.called, err)
	}
}

func TestFunctionAdapterMissingTenantFailsClosed(t *testing.T) {
	registry := executor.NewRegistry()
	fnInvoker := functioninvoker.New(nil, registry, functioninvoker.Config{Lookup: &adapterFunctionLookup{fn: &functionsquery.FunctionReadModel{}}})
	adapter, err := NewFunctionAdapter(fnInvoker)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.ResolveFunction(context.Background(), Owner{}, "fn", "name"); !errors.Is(err, ErrDenied) {
		t.Fatalf("error = %v", err)
	}
}
