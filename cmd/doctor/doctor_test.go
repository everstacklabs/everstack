package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
	providersv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1/providersconnect"
	"github.com/spf13/cobra"
)

type doctorCLIHandler struct {
	cliconnect.UnimplementedCLIServiceHandler
}

func (doctorCLIHandler) Whoami(context.Context, *connect.Request[cliv1.WhoamiRequest]) (*connect.Response[cliv1.WhoamiResponse], error) {
	return connect.NewResponse(&cliv1.WhoamiResponse{UserId: "user-1", Email: "dev@example.com", OrgId: "org-1"}), nil
}

type doctorProviderHandler struct {
	providersconnect.UnimplementedProvidersServiceHandler
}

func (doctorProviderHandler) ListConfiguredProviders(context.Context, *connect.Request[providersv1.ListConfiguredProvidersRequest]) (*connect.Response[providersv1.ListConfiguredProvidersResponse], error) {
	return connect.NewResponse(&providersv1.ListConfiguredProvidersResponse{}), nil
}

type doctorGatewayHandler struct {
	gatewayconnect.UnimplementedGatewayServiceHandler
}

func (doctorGatewayHandler) ListModels(context.Context, *connect.Request[gatewayv1.ListModelsRequest]) (*connect.Response[gatewayv1.ListModelsResponse], error) {
	return connect.NewResponse(&gatewayv1.ListModelsResponse{}), nil
}

func TestDoctorReturnsFailureAndJSONForFailingCheck(t *testing.T) {
	mux := http.NewServeMux()
	cliPath, cliHandler := cliconnect.NewCLIServiceHandler(doctorCLIHandler{})
	providerPath, providerHandler := providersconnect.NewProvidersServiceHandler(doctorProviderHandler{})
	gatewayPath, gatewayHandler := gatewayconnect.NewGatewayServiceHandler(doctorGatewayHandler{})
	mux.Handle(cliPath, cliHandler)
	mux.Handle(providerPath, providerHandler)
	mux.Handle(gatewayPath, gatewayHandler)
	server := httptest.NewServer(mux)
	defer server.Close()

	previousLatest, previousCurrent := latestVersion, currentVersion
	latestVersion = func(context.Context) (string, error) { return "v1.2.3", nil }
	currentVersion = func() string { return "v1.2.3" }
	t.Cleanup(func() { latestVersion, currentVersion = previousLatest, previousCurrent })

	previousDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previousDir) })

	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	output := &bytes.Buffer{}
	root.SetOut(output)
	root.SetErr(output)
	root.SetArgs([]string{"doctor", "--api-url", server.URL, "--api-key", "test-key", "-o", "json"})
	if err := root.Execute(); err != errChecksFailed {
		t.Fatalf("Execute() error = %v, want %v", err, errChecksFailed)
	}

	var got report
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("json output: %v\n%s", err, output.String())
	}
	if got.OK {
		t.Fatalf("report OK = true: %+v", got)
	}
	failures := 0
	for _, item := range got.Checks {
		if item.Status == "fail" {
			failures++
		}
	}
	if failures != 2 {
		t.Fatalf("failures = %d, checks = %+v", failures, got.Checks)
	}
}
