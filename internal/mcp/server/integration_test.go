package server_test

// This external test drives the real ToolProvider (serverprovider) through the
// real Handler over httptest, exercising the exact JSON-RPC sequence an MCP
// client (Claude Desktop, Cursor, Google ADK) issues: initialize → tools/list →
// tools/call. It complements server_test.go (which uses fakes for dispatch
// edge cases) by validating real tool shapes end to end. A live client
// handshake against a running binary remains the final verification step.

import (
	"bytes"
	"connectrpc.com/connect"
	"context"
	"encoding/json"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/onboarding"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/mcp"
	"github.com/everstacklabs/everstack/internal/mcp/server"
	"github.com/everstacklabs/everstack/internal/mcp/serverprovider"
)

// stubAuth attributes every request bearing any Authorization header to a fixed
// tenant; unauthenticated requests are rejected (fail closed).
type stubAuth struct{ tenant string }

func (s stubAuth) AuthenticateKey(r *http.Request) (string, string, bool) {
	if r.Header.Get("Authorization") == "" {
		return "", "", false
	}
	return s.tenant, "", true
}

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	h := server.New(serverprovider.New(serverprovider.Deps{}), stubAuth{tenant: "tenant-A"}, nil)
	return httptest.NewServer(h)
}

func rpc(t *testing.T, ts *httptest.Server, authed bool, payload string) mcp.JsonRpcResponse {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, ts.URL, bytes.NewReader([]byte(payload)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if authed {
		req.Header.Set("Authorization", "Bearer sk-test")
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if !authed {
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("want 401 unauthenticated, got %d", resp.StatusCode)
		}
		return mcp.JsonRpcResponse{}
	}
	var out mcp.JsonRpcResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

func TestFullClientSequence(t *testing.T) {
	ts := newServer(t)
	defer ts.Close()

	// 1) initialize
	init := rpc(t, ts, true, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test-client","version":"0.1"}}}`)
	var ir mcp.InitializeResult
	if err := json.Unmarshal(init.Result, &ir); err != nil {
		t.Fatalf("initialize result: %v", err)
	}
	if ir.ProtocolVersion == "" || ir.Capabilities.Tools == nil {
		t.Fatalf("bad initialize result: %+v", ir)
	}

	// 2) tools/list — the real provider's builtins must be present and well-formed.
	list := rpc(t, ts, true, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	var lr mcp.ToolListResult
	if err := json.Unmarshal(list.Result, &lr); err != nil {
		t.Fatalf("tools/list result: %v", err)
	}
	found := map[string]mcp.ToolInfo{}
	for _, tl := range lr.Tools {
		found[tl.Name] = tl
	}
	for _, want := range []string{"everstack_whoami", "everstack_echo"} {
		tl, ok := found[want]
		if !ok {
			t.Fatalf("tool %q missing from list %v", want, lr.Tools)
		}
		if tl.InputSchema == nil || tl.InputSchema["type"] != "object" {
			t.Errorf("tool %q has malformed input schema: %+v", want, tl.InputSchema)
		}
	}

	// 3) tools/call everstack_whoami — must report the authenticated tenant.
	call := rpc(t, ts, true, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"everstack_whoami","arguments":{}}}`)
	var cr mcp.ToolCallResult
	if err := json.Unmarshal(call.Result, &cr); err != nil {
		t.Fatalf("tools/call result: %v", err)
	}
	if cr.IsError || len(cr.Content) == 0 || !strings.Contains(cr.Content[0].Text, "tenant-A") {
		t.Fatalf("whoami did not report tenant-A: %+v", cr)
	}

	// 4) unauthenticated request is rejected.
	rpc(t, ts, false, `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`)
}

type setupModels struct{}

func (setupModels) ListModels(context.Context, *connect.Request[gatewaypb.ListModelsRequest]) (*connect.Response[gatewaypb.ListModelsResponse], error) {
	return connect.NewResponse(&gatewaypb.ListModelsResponse{Providers: []*gatewaypb.ProviderModels{{Provider: "test", Models: []string{"live-model"}}}}), nil
}

type gateProgress struct{ existing bool }

func (g gateProgress) Progress(context.Context, string) (onboarding.Progress, error) {
	return onboarding.Progress{Steps: []string{"agent_connected"}, Milestones: []onboarding.Milestone{{ID: "agent_connected", Backfilled: g.existing}}}, nil
}

type gateAuth struct{ surfaces []string }

func (g gateAuth) AuthenticateKey(*http.Request) (string, string, bool) {
	return "tenant-A", "key-A", true
}
func (g gateAuth) AuthenticateKeyContext(r *http.Request) (context.Context, string, string, bool) {
	return contextkeys.WithAPIKeySurfaces(r.Context(), g.surfaces), "tenant-A", "key-A", true
}

// Embedded interfaces supply no implementation: listing and denied calls must
// never execute a backend method.
type gateSandboxes struct{ serverprovider.SandboxService }
type gateAgents struct{ serverprovider.AgentService }

func TestOnboardingListAndCallPermissionsHTTP(t *testing.T) {
	for _, tc := range []struct {
		name     string
		surfaces []string
		existing bool
		writes   bool
	}{
		{name: "unscoped", writes: true}, {name: "scoped", surfaces: []string{"mcp"}},
		{name: "bot", surfaces: []string{"mcp", "inference", "a2a"}}, {name: "existing tenant", existing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := serverprovider.New(serverprovider.Deps{Models: setupModels{}, Onboarding: gateProgress{tc.existing}, Sandboxes: gateSandboxes{}, AgentCommands: gateAgents{}})
			handler := server.New(provider, gateAuth{tc.surfaces}, nil)
			req := httptest.NewRequest(http.MethodPost, "https://gateway.example/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			var response mcp.JsonRpcResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			var listed mcp.ToolListResult
			if err := json.Unmarshal(response.Result, &listed); err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for _, tool := range listed.Tools {
				seen[tool.Name] = true
			}
			for _, name := range []string{"everstack_setup", "everstack_models", "everstack_check", "sandbox_list"} {
				if !seen[name] {
					t.Errorf("read tool absent: %s", name)
				}
			}
			for _, name := range []string{"sandbox_create", "sandbox_exec", "sandbox_stop", "agent_create", "trigger_create_webhook"} {
				if seen[name] != tc.writes {
					t.Errorf("%s listed=%v", name, seen[name])
				}
				if !tc.writes {
					req := httptest.NewRequest(http.MethodPost, "https://gateway.example/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+name+`","arguments":{}}}`))
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, req)
					if !strings.Contains(rec.Body.String(), "unknown tool: "+name) {
						t.Fatalf("denied response: %s", rec.Body.String())
					}
				}
			}
		})
	}
}
func TestSetupRequestBaseURLFallback(t *testing.T) {
	for _, tc := range []struct{ name, url, forwarded, configured, want string }{
		{"http", "http://localhost:8089/mcp", "", "", "http://localhost:8089"},
		{"TLS", "https://gateway.example:8443/mcp", "", "", "https://gateway.example:8443"},
		{"proxy", "http://gateway.example/mcp", "https", "", "https://gateway.example"},
		{"configured", "http://internal:8089/mcp", "https", "https://public.example/", "https://public.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := server.New(serverprovider.New(serverprovider.Deps{PublicBaseURL: tc.configured, Models: setupModels{}}), stubAuth{"tenant-A"}, nil)
			req := httptest.NewRequest(http.MethodPost, tc.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"everstack_setup","arguments":{}}}`))
			req.Header.Set("Authorization", "Bearer NEVER-ECHO-THIS")
			req.Header.Set("X-Forwarded-Proto", tc.forwarded)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			var response mcp.JsonRpcResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			var result mcp.ToolCallResult
			if err := json.Unmarshal(response.Result, &result); err != nil {
				t.Fatal(err)
			}
			if result.IsError || len(result.Content) != 1 {
				t.Fatal(rec.Body.String())
			}
			var setup map[string]interface{}
			if err := json.Unmarshal([]byte(result.Content[0].Text), &setup); err != nil {
				t.Fatal(err)
			}
			if setup["base_url"] != tc.want || setup["openai_base_url"] != tc.want+"/v1" {
				t.Fatal(setup)
			}
			if strings.Contains(rec.Body.String(), "NEVER-ECHO-THIS") {
				t.Fatal("API key leaked")
			}
		})
	}
}
