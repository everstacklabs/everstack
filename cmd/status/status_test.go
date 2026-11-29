package status

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	cliv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	providersv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1/providersconnect"
	"github.com/spf13/cobra"
)

type statusCLIHandler struct {
	cliconnect.UnimplementedCLIServiceHandler
}

func (statusCLIHandler) Whoami(context.Context, *connect.Request[cliv1.WhoamiRequest]) (*connect.Response[cliv1.WhoamiResponse], error) {
	return connect.NewResponse(&cliv1.WhoamiResponse{UserId: "user-1", Email: "dev@example.com", OrgId: "org-1", OrgSlug: "dev"}), nil
}

type statusProviderHandler struct {
	providersconnect.UnimplementedProvidersServiceHandler
}

func (statusProviderHandler) ListConfiguredProviders(context.Context, *connect.Request[providersv1.ListConfiguredProvidersRequest]) (*connect.Response[providersv1.ListConfiguredProvidersResponse], error) {
	return connect.NewResponse(&providersv1.ListConfiguredProvidersResponse{Providers: []*providersv1.ProviderStatus{{IsConfigured: true}}}), nil
}

type statusGatewayHandler struct {
	gatewayconnect.UnimplementedGatewayServiceHandler
}

func (statusGatewayHandler) ListModels(context.Context, *connect.Request[gatewayv1.ListModelsRequest]) (*connect.Response[gatewayv1.ListModelsResponse], error) {
	return nil, connect.NewError(connect.CodeUnavailable, errors.New("model catalog offline"))
}

type statusAgentsHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
}

func (statusAgentsHandler) ListAgents(context.Context, *connect.Request[agentsv1.ListAgentsRequest]) (*connect.Response[agentsv1.ListAgentsResponse], error) {
	return connect.NewResponse(&agentsv1.ListAgentsResponse{Agents: []*agentsv1.AgentDefinition{{}, {}, {}}}), nil
}

func (statusAgentsHandler) ListSandboxInstances(context.Context, *connect.Request[agentsv1.ListSandboxInstancesRequest]) (*connect.Response[agentsv1.ListSandboxInstancesResponse], error) {
	return connect.NewResponse(&agentsv1.ListSandboxInstancesResponse{Instances: []*agentsv1.SandboxInstance{{}, {}}}), nil
}

func TestStatusDegradesWhenOneCallErrors(t *testing.T) {
	mux := http.NewServeMux()
	cliPath, cliHandler := cliconnect.NewCLIServiceHandler(statusCLIHandler{})
	providerPath, providerHandler := providersconnect.NewProvidersServiceHandler(statusProviderHandler{})
	gatewayPath, gatewayHandler := gatewayconnect.NewGatewayServiceHandler(statusGatewayHandler{})
	agentsPath, agentsHandler := agentsconnect.NewAgentsServiceHandler(statusAgentsHandler{})
	mux.Handle(cliPath, cliHandler)
	mux.Handle(providerPath, providerHandler)
	mux.Handle(gatewayPath, gatewayHandler)
	mux.Handle(agentsPath, agentsHandler)
	server := httptest.NewServer(mux)
	defer server.Close()

	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	output := &bytes.Buffer{}
	root.SetOut(output)
	root.SetErr(output)
	root.SetArgs([]string{"status", "--api-url", server.URL, "--api-key", "test-key"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	for _, want := range []string{"dev@example.com", "dev", "Configured providers", "1", "Model routing", "unavailable", "Agents", "3", "Running sandboxes", "2"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("status output missing %q:\n%s", want, output.String())
		}
	}
}

func TestStatusReportsAMissingLoginOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_API_URL", "")

	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	output := &bytes.Buffer{}
	root.SetOut(output)
	root.SetErr(output)
	root.SetArgs([]string{"status"})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if n := strings.Count(output.String(), "not logged in"); n != 1 {
		t.Fatalf("status mentions the missing login %d times, want once:\n%s", n, output.String())
	}
	for _, want := range []string{"Logged in", "Running sandboxes"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("status output missing %q:\n%s", want, output.String())
		}
	}
}
