package providers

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
	providersv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1/providersconnect"
	"github.com/spf13/cobra"
)

type providersHandler struct {
	providersconnect.UnimplementedProvidersServiceHandler
	configuredSecret string
	deletedProvider  string
	empty            bool
}

func (h *providersHandler) ListConfiguredProviders(
	context.Context,
	*connect.Request[providersv1.ListConfiguredProvidersRequest],
) (*connect.Response[providersv1.ListConfiguredProvidersResponse], error) {
	if h.empty {
		return connect.NewResponse(&providersv1.ListConfiguredProvidersResponse{}), nil
	}
	return connect.NewResponse(&providersv1.ListConfiguredProvidersResponse{
		Providers: []*providersv1.ProviderStatus{
			{
				Catalog: &providersv1.ProviderCatalogEntry{Name: "anthropic", DisplayName: "Anthropic"},
				Configuration: &providersv1.ProviderConfiguration{
					Id:            "provider-1",
					ProviderName:  "anthropic",
					ApiKey:        "masked-secret-must-not-render",
					EnabledModels: []string{"claude-sonnet-5"},
				},
				IsConfigured:          true,
				IsActive:              true,
				ConfiguredModelsCount: 1,
				AvailableModelsCount:  3,
				CatalogStatus:         "active",
			},
			{
				Catalog:       &providersv1.ProviderCatalogEntry{Name: "openai", DisplayName: "OpenAI"},
				IsConfigured:  false,
				CatalogStatus: "available",
			},
		},
	}), nil
}

func (h *providersHandler) ConfigureProvider(
	_ context.Context,
	req *connect.Request[providersv1.ConfigureProviderRequest],
) (*connect.Response[providersv1.ConfigureProviderResponse], error) {
	h.configuredSecret = req.Msg.GetApiKey()
	return connect.NewResponse(&providersv1.ConfigureProviderResponse{
		Provider: &providersv1.ProviderStatus{
			Catalog: &providersv1.ProviderCatalogEntry{Name: req.Msg.GetProviderName(), DisplayName: "Anthropic"},
			Configuration: &providersv1.ProviderConfiguration{
				Id:            "provider-1",
				ProviderName:  req.Msg.GetProviderName(),
				ApiKey:        req.Msg.GetApiKey(),
				EnabledModels: req.Msg.GetEnabledModels(),
			},
			IsConfigured: true,
			IsActive:     true,
		},
	}), nil
}

func (h *providersHandler) DeleteProviderConfiguration(
	_ context.Context,
	req *connect.Request[providersv1.DeleteProviderConfigurationRequest],
) (*connect.Response[providersv1.DeleteProviderConfigurationResponse], error) {
	h.deletedProvider = req.Msg.GetProviderName()
	return connect.NewResponse(&providersv1.DeleteProviderConfigurationResponse{
		Success: true,
		Message: "removed",
	}), nil
}

func TestListRendersTableAndJSONWithoutSecrets(t *testing.T) {
	handler := &providersHandler{}
	server := newProvidersServer(t, handler)

	table, _, err := executeProviders(t, server.URL, nil, "list")
	if err != nil {
		t.Fatalf("providers list table: %v", err)
	}
	if !strings.Contains(table, "NAME") || !strings.Contains(table, "anthropic") || !strings.Contains(table, "claude-sonnet-5") {
		t.Fatalf("table output missing provider details:\n%s", table)
	}
	if strings.Contains(table, "masked-secret-must-not-render") {
		t.Fatalf("table output leaked API key: %s", table)
	}
	if strings.Contains(table, "openai") {
		t.Fatalf("default list included unconfigured provider: %s", table)
	}

	jsonOutput, _, err := executeProviders(t, server.URL, nil, "-o", "json", "list")
	if err != nil {
		t.Fatalf("providers list json: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(jsonOutput), &decoded); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, jsonOutput)
	}
	if strings.Contains(jsonOutput, "masked-secret-must-not-render") || strings.Contains(strings.ToLower(jsonOutput), "api_key") {
		t.Fatalf("JSON output leaked API key material: %s", jsonOutput)
	}
}

func TestListAllIncludesUnconfiguredProviders(t *testing.T) {
	output, _, err := executeProviders(t, newProvidersServer(t, &providersHandler{}).URL, nil, "list", "--all")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "anthropic") || !strings.Contains(output, "openai") {
		t.Fatalf("--all output = %s", output)
	}
}

func TestListEmptyStateExplainsHowToAddProvider(t *testing.T) {
	server := newProvidersServer(t, &providersHandler{empty: true})
	output, _, err := executeProviders(t, server.URL, nil, "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "evs providers add <name>") {
		t.Fatalf("empty state = %q", output)
	}
}

func TestAddReadsSecretFromStdinAndNeverPrintsIt(t *testing.T) {
	handler := &providersHandler{}
	server := newProvidersServer(t, handler)
	const secret = "sk-ant-secret-from-stdin"

	stdout, stderr, err := executeProviders(
		t,
		server.URL,
		strings.NewReader(secret+"\n"),
		"-o", "json", "add", "anthropic", "--model", "claude-sonnet-5",
	)
	if err != nil {
		t.Fatalf("providers add: %v", err)
	}
	if handler.configuredSecret != secret {
		t.Fatalf("ConfigureProvider api_key = %q, want stdin secret", handler.configuredSecret)
	}
	if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
		t.Fatalf("secret appeared in output; stdout=%q stderr=%q", stdout, stderr)
	}
}

func TestRemoveHonorsYes(t *testing.T) {
	handler := &providersHandler{}
	server := newProvidersServer(t, handler)

	if _, _, err := executeProviders(t, server.URL, nil, "--yes", "remove", "provider-1"); err != nil {
		t.Fatalf("providers remove --yes: %v", err)
	}
	if handler.deletedProvider != "anthropic" {
		t.Fatalf("deleted provider = %q, want anthropic", handler.deletedProvider)
	}
}

func newProvidersServer(t *testing.T, handler providersconnect.ProvidersServiceHandler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := providersconnect.NewProvidersServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func executeProviders(t *testing.T, apiURL string, input *strings.Reader, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs(append([]string{"--api-url", apiURL, "--api-key", "test-api-key", "--tenant-id", "tenant-1", "providers"}, args...))
	if input != nil {
		root.SetIn(input)
	}
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}
