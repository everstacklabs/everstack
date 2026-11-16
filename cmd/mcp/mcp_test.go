package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	mcpv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/mcp/v1/mcpconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const mcpSecret = "mcp-secret-token"

type mcpHandler struct {
	mcpconnect.UnimplementedMcpServiceHandler
	empty       bool
	registered  *mcpv1.RegisterMcpServerRequest
	removedID   string
	called      *mcpv1.CallToolRequest
	getRequests []string
	updated     *mcpv1.UpdateMcpServerRequest
	health      *mcpv1.GetMcpServerHealthRequest
	healthError string
	federated   *mcpv1.ListFederatedToolsRequest
}

func (h *mcpHandler) UpdateMcpServer(_ context.Context, req *connect.Request[mcpv1.UpdateMcpServerRequest]) (*connect.Response[mcpv1.UpdateMcpServerResponse], error) {
	h.updated = req.Msg
	server := testServer()
	if req.Msg.Name != nil {
		server.Name = req.Msg.GetName()
	}
	if req.Msg.Enabled != nil {
		server.Enabled = req.Msg.GetEnabled()
	}
	if req.Msg.GetAuthConfig() != nil {
		server.AuthConfig = req.Msg.GetAuthConfig()
	}
	return connect.NewResponse(&mcpv1.UpdateMcpServerResponse{Server: server}), nil
}

func (h *mcpHandler) GetMcpServerHealth(_ context.Context, req *connect.Request[mcpv1.GetMcpServerHealthRequest]) (*connect.Response[mcpv1.GetMcpServerHealthResponse], error) {
	h.health = req.Msg
	return connect.NewResponse(&mcpv1.GetMcpServerHealthResponse{Status: mcpv1.McpServerHealthStatus_MCP_SERVER_HEALTH_STATUS_HEALTHY, LastCheck: timestamppb.New(time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)), Error: h.healthError}), nil
}

func (h *mcpHandler) ListFederatedTools(_ context.Context, req *connect.Request[mcpv1.ListFederatedToolsRequest]) (*connect.Response[mcpv1.ListFederatedToolsResponse], error) {
	h.federated = req.Msg
	return connect.NewResponse(&mcpv1.ListFederatedToolsResponse{Tools: []*mcpv1.McpTool{{Id: "tool-1", ServerId: "mcp-1", Name: "search", Description: "Search documentation"}}}), nil
}

func testServer() *mcpv1.McpServer {
	auth, _ := structpb.NewStruct(map[string]any{"token": mcpSecret})
	return &mcpv1.McpServer{
		Id: "mcp-1", Name: "docs", Url: "https://user:password@mcp.example.com/tools?token=" + mcpSecret, TransportType: mcpv1.McpTransportType_MCP_TRANSPORT_TYPE_STREAMABLE_HTTP,
		AuthType: mcpv1.McpAuthType_MCP_AUTH_TYPE_BEARER, AuthConfig: auth, Headers: map[string]string{"Authorization": mcpSecret, "Cookie": "session-cookie"},
		StdioConfig: &mcpv1.McpStdioConfig{Command: "server", Args: []string{"--api-key", mcpSecret, "DATABASE_URL=postgres://secret"}, Env: map[string]string{"ANTHROPIC_KEY": "anthropic-secret", "DATABASE_URL": "postgres://secret"}},
		Enabled:     true, HealthStatus: mcpv1.McpServerHealthStatus_MCP_SERVER_HEALTH_STATUS_HEALTHY, ToolCount: 1,
	}
}

func (h *mcpHandler) ListMcpServers(context.Context, *connect.Request[mcpv1.ListMcpServersRequest]) (*connect.Response[mcpv1.ListMcpServersResponse], error) {
	if h.empty {
		return connect.NewResponse(&mcpv1.ListMcpServersResponse{}), nil
	}
	return connect.NewResponse(&mcpv1.ListMcpServersResponse{Servers: []*mcpv1.McpServer{testServer()}}), nil
}

func (h *mcpHandler) GetMcpServer(_ context.Context, req *connect.Request[mcpv1.GetMcpServerRequest]) (*connect.Response[mcpv1.GetMcpServerResponse], error) {
	h.getRequests = append(h.getRequests, req.Msg.GetId())
	if req.Msg.GetId() != "mcp-1" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&mcpv1.GetMcpServerResponse{Server: testServer()}), nil
}

func (h *mcpHandler) RegisterMcpServer(_ context.Context, req *connect.Request[mcpv1.RegisterMcpServerRequest]) (*connect.Response[mcpv1.RegisterMcpServerResponse], error) {
	h.registered = req.Msg
	server := testServer()
	server.Name = req.Msg.GetName()
	server.AuthConfig = req.Msg.GetAuthConfig()
	server.Headers = req.Msg.GetHeaders()
	return connect.NewResponse(&mcpv1.RegisterMcpServerResponse{Server: server, Tools: []*mcpv1.McpTool{{Id: "tool-1", ServerId: server.GetId(), Name: "search", Description: "Search documentation"}}}), nil
}

func (h *mcpHandler) DeleteMcpServer(_ context.Context, req *connect.Request[mcpv1.DeleteMcpServerRequest]) (*connect.Response[mcpv1.DeleteMcpServerResponse], error) {
	h.removedID = req.Msg.GetId()
	return connect.NewResponse(&mcpv1.DeleteMcpServerResponse{}), nil
}

func (h *mcpHandler) DiscoverTools(_ context.Context, req *connect.Request[mcpv1.DiscoverToolsRequest]) (*connect.Response[mcpv1.DiscoverToolsResponse], error) {
	return connect.NewResponse(&mcpv1.DiscoverToolsResponse{Tools: []*mcpv1.McpTool{{Id: "tool-1", ServerId: req.Msg.GetServerId(), Name: "search", Description: "Search documentation"}}}), nil
}

func (h *mcpHandler) CallTool(_ context.Context, req *connect.Request[mcpv1.CallToolRequest]) (*connect.Response[mcpv1.CallToolResponse], error) {
	h.called = req.Msg
	return connect.NewResponse(&mcpv1.CallToolResponse{Result: &mcpv1.McpToolCallResult{
		Id: "call-1", ServerId: req.Msg.GetServerId(), ToolName: req.Msg.GetToolName(), Status: mcpv1.McpToolCallStatus_MCP_TOOL_CALL_STATUS_SUCCESS,
		InputArgs: req.Msg.GetArguments(), Output: "found", LatencyMs: 12,
	}}), nil
}

func TestListAndGetMaskSecretsAndSupportJSON(t *testing.T) {
	handler := &mcpHandler{}
	server := newMCPServer(t, handler)
	table, _, err := executeMCP(t, server.URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ID", "NAME", "TRANSPORT", "docs", "healthy"} {
		if !strings.Contains(table, want) {
			t.Fatalf("list table missing %q:\n%s", want, table)
		}
	}
	jsonOut, _, err := executeMCP(t, server.URL, nil, "-o", "json", "get", "docs")
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
		t.Fatalf("decode get JSON: %v\n%s", err, jsonOut)
	}
	if decoded["name"] != "docs" || !strings.Contains(jsonOut, "[REDACTED]") || !strings.Contains(jsonOut, `"Cookie": "***"`) || !strings.Contains(jsonOut, `"ANTHROPIC_KEY": "***"`) || !strings.Contains(jsonOut, "https://mcp.example.com/tools") {
		t.Fatalf("get JSON = %s", jsonOut)
	}
	if strings.Contains(table+jsonOut, mcpSecret) || strings.Contains(jsonOut, "session-cookie") || strings.Contains(jsonOut, "password@") || strings.Contains(jsonOut, "?token=") {
		t.Fatalf("MCP output leaked secret:\n%s", table+jsonOut)
	}
	raw, warning, err := executeMCP(t, server.URL, nil, "-o", "json", "get", "docs", "--show-secrets")
	if err != nil || !strings.Contains(raw, mcpSecret) || !strings.Contains(raw, "session-cookie") || !strings.Contains(warning, "Warning:") {
		t.Fatalf("raw=%q warning=%q err=%v", raw, warning, err)
	}

	_, _, err = executeMCP(t, server.URL, nil, "get", "mcp-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(handler.getRequests) != 3 {
		t.Fatalf("get requests = %#v", handler.getRequests)
	}
}

func TestListEmptyState(t *testing.T) {
	handler := &mcpHandler{empty: true}
	out, _, err := executeMCP(t, newMCPServer(t, handler).URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "evs mcp add") {
		t.Fatalf("empty state = %q", out)
	}
}

func TestAddReadsCredentialAndHeaderFilesWithoutPrintingSecrets(t *testing.T) {
	handler := &mcpHandler{}
	server := newMCPServer(t, handler)
	dir := t.TempDir()
	credentials := filepath.Join(dir, "credentials.json")
	headers := filepath.Join(dir, "headers.json")
	if err := os.WriteFile(credentials, []byte(`{"token":"`+mcpSecret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(headers, []byte(`{"Authorization":"Bearer `+mcpSecret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := executeMCP(t, server.URL, nil, "-o", "json", "add", "private", "--transport", "sse", "--url", "https://mcp.example.com/sse", "--auth", "bearer", "--credentials-file", credentials, "--headers-file", headers)
	if err != nil {
		t.Fatal(err)
	}
	if handler.registered == nil || handler.registered.GetAuthConfig().AsMap()["token"] != mcpSecret || handler.registered.GetHeaders()["Authorization"] != "Bearer "+mcpSecret {
		t.Fatalf("register request = %#v", handler.registered)
	}
	if strings.Contains(stdout+stderr, mcpSecret) {
		t.Fatalf("add output leaked secret; stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestRemoveRequiresConfirmationAndHonorsYes(t *testing.T) {
	handler := &mcpHandler{}
	server := newMCPServer(t, handler)
	withClosedStdin(t, func() {
		_, _, err := executeMCP(t, server.URL, nil, "remove", "docs")
		if err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("remove without confirmation error = %v", err)
		}
	})
	if handler.removedID != "" {
		t.Fatalf("remove ran without confirmation for %q", handler.removedID)
	}
	out, _, err := executeMCP(t, server.URL, nil, "--yes", "remove", "mcp-1")
	if err != nil {
		t.Fatal(err)
	}
	if handler.removedID != "mcp-1" || !strings.Contains(out, "Removed MCP server") {
		t.Fatalf("removed ID = %q, output = %q", handler.removedID, out)
	}
}

func TestToolsAndCall(t *testing.T) {
	handler := &mcpHandler{}
	server := newMCPServer(t, handler)
	tools, _, err := executeMCP(t, server.URL, nil, "tools", "docs")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tools, "search") || !strings.Contains(tools, "Search documentation") {
		t.Fatalf("tools output = %q", tools)
	}
	call, _, err := executeMCP(t, server.URL, nil, "-o", "json", "call", "mcp-1", "search", "-d", `{"api_token":"`+mcpSecret+`","query":"auth"}`)
	if err != nil {
		t.Fatal(err)
	}
	if handler.called == nil || handler.called.GetArguments().AsMap()["query"] != "auth" {
		t.Fatalf("call request = %#v", handler.called)
	}
	if !strings.Contains(call, "found") || strings.Contains(call, mcpSecret) {
		t.Fatalf("call output = %q", call)
	}
}

func TestUpdateSendsOnlyChangedFieldsAndNeverPrintsSecrets(t *testing.T) {
	handler := &mcpHandler{}
	server := newMCPServer(t, handler)
	credentials := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(credentials, []byte(`{"token":"`+mcpSecret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"update", "docs", "--name", "private-docs", "--enabled=false", "--credentials-file", credentials}
	out, stderr, err := executeMCP(t, server.URL, nil, args...)
	if err != nil || !strings.Contains(out, "private-docs") {
		t.Fatalf("table output = %s, stderr = %s, err = %v", out, stderr, err)
	}
	jsonArgs := append([]string{"-o", "json"}, args...)
	jsonOut, jsonErr, err := executeMCP(t, server.URL, nil, jsonArgs...)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out+stderr+jsonOut+jsonErr, mcpSecret) || !strings.Contains(jsonOut, "[REDACTED]") {
		t.Fatalf("secret handling failed; table=%q JSON=%q stderr=%q", out, jsonOut, stderr+jsonErr)
	}
	req := handler.updated
	if req.GetId() != "mcp-1" || req.Name == nil || req.GetName() != "private-docs" || req.Enabled == nil || req.GetEnabled() || req.GetAuthConfig().AsMap()["token"] != mcpSecret || req.Url != nil || req.TransportType != nil || req.AuthType != nil || req.ToolFilter != nil || req.StdioConfig != nil || len(req.GetHeaders()) != 0 {
		t.Fatalf("update request = %+v", req)
	}
}

func TestHealthSendsResolvedIDAndPrintsTableAndJSON(t *testing.T) {
	handler := &mcpHandler{}
	server := newMCPServer(t, handler)
	out, _, err := executeMCP(t, server.URL, nil, "health", "docs")
	if err != nil || !strings.Contains(out, "STATUS") || !strings.Contains(out, "healthy") {
		t.Fatalf("table output = %s, err = %v", out, err)
	}
	jsonOut, _, err := executeMCP(t, server.URL, nil, "-o", "json", "health", "docs")
	if err != nil {
		t.Fatal(err)
	}
	var decoded healthView
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || decoded.ServerID != "mcp-1" || decoded.Status != "healthy" {
		t.Fatalf("JSON output = %s, err = %v", jsonOut, err)
	}
	if handler.health.GetId() != "mcp-1" {
		t.Fatalf("health request = %+v", handler.health)
	}
}

func TestHealthMasksServerURLAndHeaderSecrets(t *testing.T) {
	handler := &mcpHandler{healthError: "dial https://user:password@mcp.example.com/tools?token=" + mcpSecret + " with Authorization " + mcpSecret + " failed"}
	server := newMCPServer(t, handler)
	for _, args := range [][]string{{"health", "docs"}, {"-o", "json", "health", "docs"}} {
		out, stderr, err := executeMCP(t, server.URL, nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out+stderr, mcpSecret) || strings.Contains(out+stderr, "password@") || strings.Contains(out+stderr, "?token=") {
			t.Fatalf("health leaked a secret: stdout=%q stderr=%q", out, stderr)
		}
		if !strings.Contains(out, "https://mcp.example.com/tools") || !strings.Contains(out, "[REDACTED]") {
			t.Fatalf("health output=%q", out)
		}
	}
}

func TestUpdateRefusesEmptyEnvironmentFile(t *testing.T) {
	for _, tt := range []struct {
		name string
		arg  string
	}{
		{name: "empty flag", arg: ""},
		{name: "empty object", arg: "{}"},
		{name: "null", arg: "null"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			handler := &mcpHandler{}
			value := tt.arg
			if tt.arg != "" {
				value = filepath.Join(t.TempDir(), "env.json")
				if err := os.WriteFile(value, []byte(tt.arg), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, _, err := executeMCP(t, newMCPServer(t, handler).URL, nil, "update", "docs", "--env-file="+value)
			if err == nil || !strings.Contains(err.Error(), "non-empty") {
				t.Fatalf("err=%v", err)
			}
			if handler.updated != nil {
				t.Fatalf("update sent with empty environment: %+v", handler.updated)
			}
		})
	}
}

func TestFederatedToolsSendsFiltersAndPrintsTableAndJSON(t *testing.T) {
	handler := &mcpHandler{}
	server := newMCPServer(t, handler)
	args := []string{"federated-tools", "--server", "docs", "--name-prefix", "sea"}
	out, _, err := executeMCP(t, server.URL, nil, args...)
	if err != nil || !strings.Contains(out, "SERVER ID") || !strings.Contains(out, "search") {
		t.Fatalf("table output = %s, err = %v", out, err)
	}
	jsonArgs := append([]string{"-o", "json"}, args...)
	jsonOut, _, err := executeMCP(t, server.URL, nil, jsonArgs...)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil || len(decoded["tools"].([]any)) != 1 {
		t.Fatalf("JSON output = %s, err = %v", jsonOut, err)
	}
	if strings.Join(handler.federated.GetServerIds(), ",") != "mcp-1" || handler.federated.GetNamePrefix() != "sea" {
		t.Fatalf("federated request = %+v", handler.federated)
	}
}

func newMCPServer(t *testing.T, handler mcpconnect.McpServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := mcpconnect.NewMcpServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeMCP(t *testing.T, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_OUTPUT", "")
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-key", "mcp"}, args...))
	if input != nil {
		root.SetIn(input)
	}
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.ExecuteContext(context.Background())
	return stdout.String(), stderr.String(), err
}

func withClosedStdin(t *testing.T, run func()) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = read
	t.Cleanup(func() {
		os.Stdin = original
		_ = read.Close()
	})
	run()
	os.Stdin = original
}
