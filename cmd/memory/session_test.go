package memory_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/memory"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	memorypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/memory/v1/memorypbconnect"
)

type memoryConnectHandler struct {
	memorypbconnect.UnimplementedMemoryServiceHandler
	t      *testing.T
	token  string
	apiKey string
	called bool
	tenant string
}

func (h *memoryConnectHandler) ListCollections(_ context.Context, req *connect.Request[memorypb.ListCollectionsRequest]) (*connect.Response[memorypb.ListCollectionsResponse], error) {
	h.called = true
	if h.token != "" {
		if got := req.Header().Get("Authorization"); got != "Bearer "+h.token {
			h.t.Errorf("Authorization header = %q, want saved device token", got)
			return nil, connect.NewError(connect.CodeUnauthenticated, nil)
		}
	}
	if h.apiKey != "" {
		if got := req.Header().Get("x-evs-api-key"); got != h.apiKey {
			h.t.Errorf("x-evs-api-key header = %q, want saved API key", got)
			return nil, connect.NewError(connect.CodeUnauthenticated, nil)
		}
	}
	if got := req.Msg.GetTenantId(); got != h.tenant {
		h.t.Errorf("tenant_id = %q, want %q", got, h.tenant)
	}
	return connect.NewResponse(&memorypb.ListCollectionsResponse{}), nil
}

func TestCollectionsListUsesActiveLoginWithoutConnectionFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")

	const apiKey = "saved-api-key"
	handler := &memoryConnectHandler{t: t, apiKey: apiKey}
	path, connectHandler := memorypbconnect.NewMemoryServiceHandler(handler)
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

	cmd := memory.New()
	cmd.SetArgs([]string{"collections", "list"})
	cmd.SilenceUsage = true
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("memory collections list after login: %v", err)
	}
	if !handler.called {
		t.Fatal("memory collections list did not use the API endpoint saved by login")
	}
}

func TestCollectionsListUsesSavedDeviceLoginWithoutConnectionFlags(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")

	const accessToken = "saved-device-token"
	handler := &memoryConnectHandler{t: t, token: accessToken}
	path, connectHandler := memorypbconnect.NewMemoryServiceHandler(handler)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/memory/") {
			t.Errorf("memory collections list used REST path %s", r.URL.Path)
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

	cmd := memory.New()
	cmd.SetArgs([]string{"collections", "list"})
	cmd.SilenceUsage = true
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("memory collections list after device login: %v", err)
	}
	if !handler.called {
		t.Fatal("memory collections list did not call the Connect handler")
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
		if strings.HasPrefix(r.URL.Path, "/v1/memory/") {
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
		{"collections get", memorypbconnect.MemoryServiceGetCollectionProcedure, []string{"collections", "get", "test"}},
		{"collections create", memorypbconnect.MemoryServiceCreateCollectionProcedure, []string{"collections", "create", "test"}},
		{"collections delete", memorypbconnect.MemoryServiceDeleteCollectionProcedure, []string{"collections", "delete", "test"}},
		{"query", memorypbconnect.MemoryServiceQueryCollectionProcedure, []string{"query", "test", "question"}},
		{"add", memorypbconnect.MemoryServiceAddDocumentsProcedure, []string{"add", "test", "--content", "document"}},
		{"analytics", memorypbconnect.MemoryServiceGetMemoryAnalyticsProcedure, []string{"analytics"}},
		{"setup", memorypbconnect.MemoryServiceSetupPgVectorProcedure, []string{"setup"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectedPath = tt.path
			requestSeen = false
			cmd := memory.New()
			cmd.SetArgs(tt.args)
			cmd.SilenceUsage = true
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			if err := cmd.Execute(); err == nil {
				t.Fatal("command unexpectedly succeeded against rejecting fake server")
			}
			if !requestSeen {
				t.Fatal("command did not make a Connect request")
			}
		})
	}
}

func TestCollectionsListUsesTenantFromEnvironment(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "tenant-from-environment")

	handler := &memoryConnectHandler{t: t, apiKey: "saved-api-key", tenant: "tenant-from-environment"}
	path, connectHandler := memorypbconnect.NewMemoryServiceHandler(handler)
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
	if err := credentials.Save("default", credentials.Token{APIKey: "saved-api-key"}); err != nil {
		t.Fatalf("save CLI credentials: %v", err)
	}

	cmd := memory.New()
	cmd.SetArgs([]string{"collections", "list"})
	cmd.SilenceUsage = true
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("memory collections list: %v", err)
	}
}
