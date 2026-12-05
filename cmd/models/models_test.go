package models

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	"github.com/spf13/cobra"
)

type gatewayHandler struct {
	gatewayconnect.UnimplementedGatewayServiceHandler
}

func (gatewayHandler) ListModels(
	context.Context,
	*connect.Request[gatewayv1.ListModelsRequest],
) (*connect.Response[gatewayv1.ListModelsResponse], error) {
	return connect.NewResponse(&gatewayv1.ListModelsResponse{
		Providers: []*gatewayv1.ProviderModels{
			{Provider: "anthropic", Models: []string{"claude-sonnet-5", "claude-haiku-4.5"}},
		},
	}), nil
}

func TestListRendersTableAndJSON(t *testing.T) {
	server := newGatewayServer(t)

	table, err := executeModels(t, server.URL, "list")
	if err != nil {
		t.Fatalf("models list table: %v", err)
	}
	if !strings.Contains(table, "MODEL") || !strings.Contains(table, "PROVIDER") || !strings.Contains(table, "claude-sonnet-5") {
		t.Fatalf("table output missing model details:\n%s", table)
	}

	jsonOutput, err := executeModels(t, server.URL, "-o", "json", "list")
	if err != nil {
		t.Fatalf("models list json: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOutput), &decoded); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, jsonOutput)
	}
	models, ok := decoded["models"].([]any)
	if !ok || len(models) != 2 {
		t.Fatalf("JSON models = %#v, want two entries", decoded["models"])
	}
}

func newGatewayServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, handler := gatewayconnect.NewGatewayServiceHandler(gatewayHandler{})
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeModels(t *testing.T, apiURL string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-api-key", "--tenant-id", "tenant-1", "models"}, args...))
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.Execute()
	return stdout.String(), err
}
