package executors

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/api/workflowactions"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

type ActionCaller interface {
	Call(context.Context, string, string, map[string]any) (map[string]any, error)
}

func mappedArguments(node *engine.GraphNode, ec *engine.ExecutionContext) (map[string]any, error) {
	args, ok := node.Config["arguments"].(map[string]any)
	if !ok && node.Config["arguments"] != nil {
		return nil, fmt.Errorf("arguments must be an object")
	}
	mapped, err := ec.MapValue(args, nil)
	if err != nil {
		return nil, err
	}
	return mapped.(map[string]any), nil
}

type WorkspaceExecutor struct{ Actions ActionCaller }

func (*WorkspaceExecutor) NodeType() string { return "workspace" }
func (e *WorkspaceExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	id := node.GetConfigString("action")
	if id == "" || id == workflowactions.MCPCall {
		return fail("choose a workspace action")
	}
	if e.Actions == nil {
		return fail("workspace actions unavailable")
	}
	args, err := mappedArguments(node, ec)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	value, err := e.Actions.Call(ctx, ec.TenantID, id, args)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	ec.SetNodeData("action", id)
	return dataResult(value)
}

type MCPToolExecutor struct{ Actions ActionCaller }

func (*MCPToolExecutor) NodeType() string { return "mcpTool" }
func (e *MCPToolExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	serverID := strings.TrimSpace(node.GetConfigString("serverId"))
	name := strings.TrimSpace(node.GetConfigString("toolName"))
	if name == "" || serverID == "" {
		return fail("choose an MCP server and tool")
	}
	if e.Actions == nil {
		return fail("MCP tools unavailable")
	}
	args, err := mappedArguments(node, ec)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	value, err := e.Actions.Call(ctx, ec.TenantID, workflowactions.MCPCall, map[string]any{"serverId": serverID, "toolName": name, "arguments": args})
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	result, ok := value["result"].(map[string]any)
	if !ok || result["status"] != "MCP_TOOL_CALL_STATUS_SUCCESS" {
		return fail("MCP tool %q returned an error", name)
	}
	ec.SetNodeData("tool", name)
	ec.SetNodeData("server_id", serverID)
	text, _ := result["output"].(string)
	var parsed any
	if json.Unmarshal([]byte(text), &parsed) != nil {
		parsed = text
	}
	return dataResult(map[string]any{"tool": name, "serverId": serverID, "result": parsed, "content": text})
}
