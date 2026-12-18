package sandbox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/sandbox"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"github.com/spf13/cobra"
)

type sandboxConnectHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
	t         *testing.T
	token     string
	apiKey    string
	called    bool
	tenant    string
	instances []*agentspb.SandboxInstance
	sshInfo   *agentspb.GetSandboxSSHInfoResponse
	instance  *agentspb.SandboxInstance
}

func (h *sandboxConnectHandler) checkAuth(header http.Header) error {
	if h.token != "" {
		if got := header.Get("Authorization"); got != "Bearer "+h.token {
			h.t.Errorf("Authorization header = %q, want saved device token", got)
			return connect.NewError(connect.CodeUnauthenticated, nil)
		}
	}
	if h.apiKey != "" {
		if got := header.Get("x-evs-api-key"); got != h.apiKey {
			h.t.Errorf("x-evs-api-key header = %q, want saved API key", got)
			return connect.NewError(connect.CodeUnauthenticated, nil)
		}
	}
	return nil
}

func (h *sandboxConnectHandler) ListSandboxInstances(_ context.Context, req *connect.Request[agentspb.ListSandboxInstancesRequest]) (*connect.Response[agentspb.ListSandboxInstancesResponse], error) {
	h.called = true
	if err := h.checkAuth(req.Header()); err != nil {
		return nil, err
	}
	if got := req.Msg.GetTenantId(); got != h.tenant {
		h.t.Errorf("tenant_id = %q, want %q", got, h.tenant)
	}
	return connect.NewResponse(&agentspb.ListSandboxInstancesResponse{Instances: h.instances, Total: int32(len(h.instances))}), nil
}

func (h *sandboxConnectHandler) GetSandboxSSHInfo(_ context.Context, req *connect.Request[agentspb.GetSandboxSSHInfoRequest]) (*connect.Response[agentspb.GetSandboxSSHInfoResponse], error) {
	if err := h.checkAuth(req.Header()); err != nil {
		return nil, err
	}
	if h.sshInfo == nil {
		h.sshInfo = &agentspb.GetSandboxSSHInfoResponse{}
	}
	return connect.NewResponse(h.sshInfo), nil
}

func (h *sandboxConnectHandler) GetSandboxInstance(_ context.Context, req *connect.Request[agentspb.GetSandboxInstanceRequest]) (*connect.Response[agentspb.GetSandboxInstanceResponse], error) {
	if err := h.checkAuth(req.Header()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&agentspb.GetSandboxInstanceResponse{Instance: h.instance}), nil
}

func TestJSONFlagAndOutputFlagAreEquivalent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_KEY", "test-key")
	t.Setenv("EVS_TENANT_ID", "")

	handler := &sandboxConnectHandler{t: t, apiKey: "test-key", instances: []*agentspb.SandboxInstance{{Id: "sandbox-1", Status: agentspb.SandboxStatus_SANDBOX_STATUS_RUNNING}}}
	path, connectHandler := agentsconnect.NewAgentsServiceHandler(handler)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, path) {
			http.NotFound(w, r)
			return
		}
		connectHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("EVS_API_URL", server.URL)

	run := func(args ...string) string {
		t.Helper()
		root := &cobra.Command{Use: "evs"}
		cmdutil.AddGlobalFlags(root)
		root.AddCommand(sandbox.New())
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(io.Discard)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("Execute(%v): %v", args, err)
		}
		return out.String()
	}

	legacy := run("sandbox", "list", "--json")
	shared := run("sandbox", "list", "--output", "json")
	if legacy != shared {
		t.Fatalf("--json output:\n%s\n--output json output:\n%s", legacy, shared)
	}
}

func TestListUsesActiveLoginWithoutConnectionFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")

	const apiKey = "saved-api-key"
	handler := &sandboxConnectHandler{t: t, apiKey: apiKey}
	path, connectHandler := agentsconnect.NewAgentsServiceHandler(handler)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, path) {
			http.NotFound(w, r)
			return
		}
		connectHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	cfg := &clicfg.Config{
		ActiveContext: "default",
		Contexts: map[string]clicfg.Context{
			"default": {APIURL: server.URL},
		},
	}
	if err := clicfg.Save(cfg); err != nil {
		t.Fatalf("save CLI config: %v", err)
	}
	if err := credentials.Save("default", credentials.Token{APIKey: apiKey}); err != nil {
		t.Fatalf("save CLI credentials: %v", err)
	}

	cmd := sandbox.New()
	cmd.SetArgs([]string{"list"})
	cmd.SilenceUsage = true
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("sandbox list after login: %v", err)
	}
	if !handler.called {
		t.Fatal("sandbox list did not use the API endpoint saved by login")
	}
}

func TestListUsesSavedDeviceLoginWithoutConnectionFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")

	const accessToken = "saved-device-token"
	handler := &sandboxConnectHandler{t: t, token: accessToken}
	path, connectHandler := agentsconnect.NewAgentsServiceHandler(handler)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/sandbox/") {
			t.Errorf("sandbox list used REST path %s", r.URL.Path)
			http.Error(w, "REST transport is not accepted", http.StatusTeapot)
			return
		}
		if !strings.HasPrefix(r.URL.Path, path) {
			t.Errorf("request path = %q, want Connect prefix %q", r.URL.Path, path)
			http.NotFound(w, r)
			return
		}
		connectHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	cfg := &clicfg.Config{
		ActiveContext: "default",
		Contexts: map[string]clicfg.Context{
			"default": {APIURL: server.URL},
		},
	}
	if err := clicfg.Save(cfg); err != nil {
		t.Fatalf("save CLI config: %v", err)
	}
	if err := credentials.Save("default", credentials.Token{AccessToken: accessToken}); err != nil {
		t.Fatalf("save CLI credentials: %v", err)
	}

	cmd := sandbox.New()
	cmd.SetArgs([]string{"list"})
	cmd.SilenceUsage = true
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("sandbox list after device login: %v", err)
	}
	if !handler.called {
		t.Fatal("sandbox list did not call the Connect handler")
	}
}

func TestPortedCommandsUseConnectWithSavedDeviceLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")

	const accessToken = "saved-device-token"
	var expectedPath string
	requestSeen := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestSeen = true
		if strings.HasPrefix(r.URL.Path, "/v1/sandbox/") || strings.HasPrefix(r.URL.Path, "/v1/settings/ssh-keys") {
			t.Errorf("ported command used REST path %s", r.URL.Path)
		}
		if r.URL.Path != expectedPath {
			t.Errorf("request path = %q, want %q", r.URL.Path, expectedPath)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+accessToken {
			t.Errorf("Authorization header = %q, want saved device token", got)
		}
		http.Error(w, "stop after transport assertion", http.StatusTeapot)
	}))
	t.Cleanup(server.Close)

	cfg := &clicfg.Config{ActiveContext: "default", Contexts: map[string]clicfg.Context{"default": {APIURL: server.URL}}}
	if err := clicfg.Save(cfg); err != nil {
		t.Fatalf("save CLI config: %v", err)
	}
	if err := credentials.Save("default", credentials.Token{AccessToken: accessToken}); err != nil {
		t.Fatalf("save CLI credentials: %v", err)
	}

	tests := []struct {
		name string
		path string
		args []string
	}{
		{"create", agentsconnect.AgentsServiceCreateSandboxProcedure, []string{"create"}},
		{"get", agentsconnect.AgentsServiceGetSandboxInstanceProcedure, []string{"get", "sandbox-1"}},
		{"overview", agentsconnect.AgentsServiceGetSandboxOverviewProcedure, []string{"overview"}},
		{"stats", agentsconnect.AgentsServiceGetSandboxStatsProcedure, []string{"stats", "sandbox-1", "--session-id", "session-1"}},
		{"events", agentsconnect.AgentsServiceListSandboxEventsProcedure, []string{"events", "sandbox-1"}},
		{"destroy", agentsconnect.AgentsServiceDestroySandboxProcedure, []string{"destroy", "sandbox-1", "--session-id", "session-1", "--yes"}},
		{"stop", agentsconnect.AgentsServiceStopSandboxProcedure, []string{"stop", "sandbox-1"}},
		{"revive", agentsconnect.AgentsServiceReviveSandboxProcedure, []string{"revive", "sbx_1"}},
		{"start", agentsconnect.AgentsServiceReviveSandboxProcedure, []string{"start", "sbx_1"}},
		{"wake", agentsconnect.AgentsServiceReviveSandboxProcedure, []string{"wake", "sbx_1"}},
		{"terminate", agentsconnect.AgentsServiceTerminateSandboxProcedure, []string{"terminate", "sandbox-1"}},
		{"recreate", agentsconnect.AgentsServiceRecreateSandboxProcedure, []string{"recreate", "sandbox-1"}},
		{"ports expose", agentsconnect.AgentsServiceExposePortProcedure, []string{"ports", "expose", "sandbox-1", "8080", "--session-id", "session-1"}},
		{"ports unexpose", agentsconnect.AgentsServiceUnexposePortProcedure, []string{"ports", "unexpose", "sandbox-1", "8080", "--session-id", "session-1"}},
		{"ports list", agentsconnect.AgentsServiceListExposedPortsProcedure, []string{"ports", "list", "sandbox-1", "--session-id", "session-1"}},
		{"ports detect", agentsconnect.AgentsServiceDetectListeningPortsProcedure, []string{"ports", "detect", "sandbox-1", "--session-id", "session-1"}},
		{"ssh-info", agentsconnect.AgentsServiceGetSandboxSSHInfoProcedure, []string{"ssh-info", "sandbox-1"}},
		{"ssh-keys add", agentsconnect.AgentsServiceAddSSHKeyProcedure, []string{"ssh-keys", "add", "--name", "test", "--public-key", "ssh-ed25519 test"}},
		{"ssh-keys list", agentsconnect.AgentsServiceListSSHKeysProcedure, []string{"ssh-keys", "list"}},
		{"ssh-keys delete", agentsconnect.AgentsServiceDeleteSSHKeyProcedure, []string{"ssh-keys", "delete", "1"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectedPath = tt.path
			requestSeen = false
			cmd := &cobra.Command{Use: "evs"}
			cmdutil.AddGlobalFlags(cmd)
			cmd.AddCommand(sandbox.New())
			cmd.SetArgs(append([]string{"sandbox"}, tt.args...))
			cmd.SilenceUsage = true
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			if err := cmd.Execute(); err == nil {
				t.Fatal("command unexpectedly succeeded against rejecting fake server")
			}
			if !requestSeen {
				t.Fatal("command did not make a Connect request")
			}
		})
	}
}

func TestListWithoutLoginFailsBeforeCallingTheAPI(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")

	requestReceived := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestReceived = true
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	cfg := &clicfg.Config{
		ActiveContext: "default",
		Contexts: map[string]clicfg.Context{
			"default": {APIURL: server.URL},
		},
	}
	if err := clicfg.Save(cfg); err != nil {
		t.Fatalf("save CLI config: %v", err)
	}

	cmd := sandbox.New()
	cmd.SetArgs([]string{"list"})
	cmd.SilenceUsage = true
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "evs login") {
		t.Fatalf("sandbox list error = %v, want login guidance", err)
	}
	if requestReceived {
		t.Fatal("sandbox list called the API without a credential")
	}
}

func TestExecUsesVerifiedHostScopeFromActiveLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/process/sessions"):
			var body map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode create request: %v", err)
			}
			if got, ok := body["tenant_id"]; ok {
				t.Errorf("tenant_id = %#v, want no client-supplied tenant override", got)
			}
			_, _ = w.Write([]byte(`{"session_id":"session-1"}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/process/sessions/session-1/exec"):
			var body map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode exec request: %v", err)
			}
			if got, ok := body["tenant_id"]; ok {
				t.Errorf("tenant_id = %#v, want no client-supplied tenant override", got)
			}
			_, _ = w.Write([]byte(`{"output":"","exit_code":0,"timed_out":false}`))
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/process/sessions/session-1"):
			_, _ = w.Write([]byte(`{"deleted":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	cfg := &clicfg.Config{
		ActiveContext: "default",
		Contexts: map[string]clicfg.Context{
			"default": {APIURL: server.URL},
		},
	}
	if err := clicfg.Save(cfg); err != nil {
		t.Fatalf("save CLI config: %v", err)
	}
	if err := credentials.Save("default", credentials.Token{
		AccessToken: "saved-device-token",
		OrgID:       "org-from-login",
	}); err != nil {
		t.Fatalf("save CLI credentials: %v", err)
	}

	cmd := sandbox.New()
	cmd.SetArgs([]string{"exec", "sandbox-1", "true"})
	cmd.SilenceUsage = true
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("sandbox exec after login: %v", err)
	}
}

func TestExecWithAPIKeyStillRequiresExplicitTenant(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_KEY", "saved-api-key")
	t.Setenv("EVS_TENANT_ID", "")

	requestReceived := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestReceived = true
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	t.Setenv("EVS_API_URL", server.URL)

	cmd := sandbox.New()
	cmd.SetArgs([]string{"exec", "sandbox-1", "true"})
	cmd.SilenceUsage = true
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "--tenant-id") {
		t.Fatalf("sandbox exec error = %v, want explicit tenant guidance", err)
	}
	if requestReceived {
		t.Fatal("sandbox exec called the API without an instance tenant for API-key authentication")
	}
}

func TestSSHInfoUsesSavedDeviceLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")

	const accessToken = "saved-device-token"
	handler := &sandboxConnectHandler{
		t:        t,
		token:    accessToken,
		sshInfo:  &agentspb.GetSandboxSSHInfoResponse{Enabled: true, Host: "sandbox.example", Port: 22, SandboxId: "sandbox-1"},
		instance: &agentspb.SandboxInstance{Id: "sandbox-1", Image: "sandbox:image"},
	}
	path, connectHandler := agentsconnect.NewAgentsServiceHandler(handler)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, path) {
			http.NotFound(w, r)
			return
		}
		connectHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	cfg := &clicfg.Config{
		ActiveContext: "default",
		Contexts: map[string]clicfg.Context{
			"default": {APIURL: server.URL},
		},
	}
	if err := clicfg.Save(cfg); err != nil {
		t.Fatalf("save CLI config: %v", err)
	}
	if err := credentials.Save("default", credentials.Token{
		AccessToken: accessToken,
		OrgID:       "org-from-login",
	}); err != nil {
		t.Fatalf("save CLI credentials: %v", err)
	}

	cmd := sandbox.New()
	cmd.SetArgs([]string{"ssh-info", "sandbox-1", "--json"})
	cmd.SilenceUsage = true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("sandbox ssh-info after login: %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode ssh-info JSON: %v", err)
	}
	if got["image"] != "sandbox:image" || got["host"] != "sandbox.example" || got["enabled"] != true {
		t.Fatalf("ssh-info JSON = %#v, want legacy fields preserved", got)
	}
}
