package toolloop

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
)

type toolLoopExecutor struct {
	result *executor.ToolResult
	err    error
}

func TestToolLoopUsesStableMessageForLookupFailures(t *testing.T) {
	lookupErr := errors.New("database connection includes private details")
	fnInvoker := functioninvoker.New(nil, executor.NewRegistry(), functioninvoker.Config{
		Lookup: &failingToolLoopLookup{err: lookupErr},
	})
	handler := NewHandler(fnInvoker, DefaultConfig())
	result, err := handler.executeToolCall(context.Background(), &ExecutionContext{TenantID: "tenant-a"}, ToolCallMessage{
		ID: "call-1", Function: ToolCallFunction{Name: "lookup", Arguments: `{}`},
	})
	if !errors.Is(err, functioninvoker.ErrFunctionLookup) {
		t.Fatalf("error = %v, want lookup failure", err)
	}
	if got, want := result.Content, `{"error":"function 'lookup' not found or not enabled"}`; got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

type failingToolLoopLookup struct {
	err error
}

func (*failingToolLoopLookup) GetFunctionByID(context.Context, string, string) (*functionsquery.FunctionReadModel, error) {
	return nil, errors.New("unexpected id lookup")
}

func (l *failingToolLoopLookup) GetFunctionByName(context.Context, string, string) (*functionsquery.FunctionReadModel, error) {
	return nil, l.err
}

func (*failingToolLoopLookup) ListEnabledFunctionNames(context.Context, string) ([]string, error) {
	return nil, nil
}

func TestToolLoopUsesGenericMessageForInvokerFailures(t *testing.T) {
	lookup := &ownershipLookup{entries: map[string]*functionsquery.FunctionReadModel{
		"fn": {ID: "55555555-5555-4555-8555-555555555555", TenantID: "tenant-a", Name: "fn", Mode: "webhook", Enabled: true},
	}}
	handler := NewHandler(functioninvoker.New(nil, executor.NewRegistry(), functioninvoker.Config{Lookup: lookup}), DefaultConfig())
	result, err := handler.executeToolCall(context.Background(), &ExecutionContext{TenantID: "tenant-a"}, ToolCallMessage{
		ID: "call-1", Function: ToolCallFunction{Name: "fn", Arguments: `{}`},
	})
	if !errors.Is(err, functioninvoker.ErrNoExecutorAvailable) {
		t.Fatalf("error = %v, want no executor", err)
	}
	if got, want := result.Content, `{"error":"function execution failed"}`; got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

func (*toolLoopExecutor) Mode() executor.ExecutionMode { return executor.ModeWebhook }
func (e *toolLoopExecutor) Execute(context.Context, *executor.ExecutionContext, *executor.FunctionConfig, map[string]interface{}) (*executor.ToolResult, error) {
	copy := *e.result
	return &copy, e.err
}

func TestToolLoopResultContentIsPreservedThroughInvoker(t *testing.T) {
	for _, tc := range []struct {
		name string
		tool *executor.ToolResult
		want string
	}{
		{name: "success", tool: &executor.ToolResult{Success: true, Content: map[string]interface{}{"ok": true}}, want: `{"ok":true}`},
		{name: "failure", tool: &executor.ToolResult{Success: false, Error: "boom"}, want: `{"error":"boom"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lookup := &ownershipLookup{entries: map[string]*functionsquery.FunctionReadModel{
				"fn": {ID: "fn-id", TenantID: "tenant-a", Name: "fn", Mode: "webhook", Enabled: true, TimeoutMs: 1000},
			}}
			registry := executor.NewRegistry()
			registry.RegisterExecutor(&toolLoopExecutor{result: tc.tool})
			fnInvoker := functioninvoker.New(nil, registry, functioninvoker.Config{Lookup: lookup})
			handler := NewHandler(fnInvoker, DefaultConfig())
			result, _ := handler.executeToolCall(context.Background(), &ExecutionContext{TenantID: "tenant-a"}, ToolCallMessage{
				ID: "call-1", Function: ToolCallFunction{Name: "fn", Arguments: `{}`},
			})
			if result.Content != tc.want {
				t.Fatalf("content = %q, want %q", result.Content, tc.want)
			}
		})
	}
}

// An error message with characters JSON escapes still gives the model valid
// JSON.
func TestToolErrorContentIsValidJSON(t *testing.T) {
	msg := "bad \"quote\" \\ and\nnewline"
	var got map[string]string
	if err := json.Unmarshal([]byte(toolErrorContent(msg)), &got); err != nil || got["error"] != msg {
		t.Fatalf("content %q decodes to %v, %v", toolErrorContent(msg), got, err)
	}
}
