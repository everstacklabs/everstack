package toolloop

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
)

type toolLoopExecutor struct {
	result *executor.ToolResult
	err    error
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
		{name: "failure", tool: &executor.ToolResult{Success: false, Error: "boom"}, want: `{"error": "boom"}`},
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
