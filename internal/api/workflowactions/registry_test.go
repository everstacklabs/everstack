package workflowactions_test

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	"github.com/everstacklabs/everstack/internal/api/workflowactions"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
	"github.com/everstacklabs/everstack/internal/workflows/engine/executors"
	mcp "github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1/mcpconnect"
)

type toolsService struct {
	mcpconnect.UnimplementedMcpServiceHandler
	calls int
}

func (s *toolsService) CallTool(ctx context.Context, req *connect.Request[mcp.CallToolRequest]) (*connect.Response[mcp.CallToolResponse], error) {
	s.calls++
	if req.Msg.TenantId != "tenant-a" || contextkeys.GetTenantID(ctx) != "tenant-a" || req.Msg.ServerId != "42" || req.Msg.ToolName != "search" || req.Msg.Arguments.AsMap()["count"] != float64(5) || req.Header().Get("Cookie") != "" || req.Header().Get("Authorization") != "" {
		return nil, errors.New("unexpected action")
	}
	return connect.NewResponse(&mcp.CallToolResponse{Result: &mcp.McpToolCallResult{
		Status: mcp.McpToolCallStatus_MCP_TOOL_CALL_STATUS_SUCCESS, Output: `{"matches":[1,2,3]}`,
	}}), nil
}

func TestOnlySupportedScopedActionsUseOriginalConnectInterceptorChain(t *testing.T) {
	reg := &workflowactions.Registry{}
	svc := &toolsService{}
	var blocked bool
	guard := connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if blocked {
				return nil, connect.NewError(connect.CodePermissionDenied, errors.New("denied by test policy"))
			}
			return next(ctx, req)
		}
	})
	prefix, handler := mcpconnect.NewMcpServiceHandler(svc, connect.WithInterceptors(middleware.NewAPIKeyInterceptor(false), guard))
	reg.Register(prefix, mcp.File_everstack_mcp_v1_mcp_service_proto, handler)
	ctx := contextkeys.WithTenantID(context.Background(), "tenant-a")
	if actions := reg.List(ctx); len(actions) != 2 || actions[0].Method != "GetMcpServerHealth" || actions[0].Permission != "mcp.write" || actions[1].Permission != "mcp.read" {
		t.Fatalf("unexpected catalog: %v", actions)
	}
	user := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(ctx, "operator"))
	restricted := contextkeys.WithAPIKeySurfaces(contextkeys.WithAuthenticatedAPIKeyID(ctx, "tenant-a", "keyhash", "key-id"), []string{apikey.RestrictedPolicy, "api:workflows.write"})
	if actions := reg.List(restricted); len(actions) != 0 {
		t.Fatalf("workflows-only key received MCP actions: %v", actions)
	}
	read := contextkeys.WithAPIKeySurfaces(restricted, []string{apikey.RestrictedPolicy, "api:mcp.read", "api:workflows.write"})
	if actions := reg.List(read); len(actions) != 2 || actions[0].Method != "GetMcpServerHealth" || actions[1].Method != "ListFederatedTools" {
		t.Fatalf("read key received unexpected catalog: %v", actions)
	}
	for _, tc := range []struct {
		ctx          context.Context
		tenant, path string
		args         map[string]any
	}{
		{ctx, "tenant-a", workflowactions.MCPCall, map[string]any{}},
		{restricted, "tenant-a", workflowactions.MCPCall, map[string]any{}},
		{read, "tenant-a", workflowactions.MCPCall, map[string]any{}},
		{user, "tenant-b", workflowactions.MCPCall, map[string]any{}},
		{user, "tenant-a", workflowactions.MCPCall, map[string]any{"tenant_id": "tenant-b"}},
		{user, "tenant-a", workflowactions.MCPCall, map[string]any{"tenantId": "tenant-b"}},
		{user, "tenant-a", workflowactions.MCPCall, map[string]any{"unknown": true}},
		{user, "tenant-a", "/everstack.mcp.v1.McpService/DeleteMcpServer", map[string]any{}},
		{user, "tenant-a", "https://example.invalid", map[string]any{}},
	} {
		if _, err := reg.Call(tc.ctx, tc.tenant, tc.path, tc.args); err == nil {
			t.Errorf("unsafe action %s accepted", tc.path)
		}
	}
	if svc.calls != 0 {
		t.Fatal("unauthorized call reached service")
	}
	ec := engine.NewExecutionContext()
	ec.TenantID = "tenant-a"
	ec.SetVariable("limit", float64(5))
	node := &engine.GraphNode{Config: map[string]any{"serverId": "42", "toolName": "search", "arguments": map[string]any{"count": "{{$var.limit}}"}}}
	exec := &executors.MCPToolExecutor{Actions: reg}
	res := exec.Execute(user, node, ec)
	if res.Error != nil || svc.calls != 1 || engine.Text(res.Output["result"]) != `{"matches":[1,2,3]}` {
		t.Fatalf("MCP call: %+v / %d", res, svc.calls)
	}
	blocked = true
	res = exec.Execute(user, node, ec)
	if res.Error == nil || svc.calls != 1 {
		t.Fatal("action bypassed normal interceptor")
	}
}
