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

type doctorAPIKeyCLIHandler struct {
	cliconnect.UnimplementedCLIServiceHandler
}

// An API key resolves to an org but no person.
func (doctorAPIKeyCLIHandler) Whoami(context.Context, *connect.Request[cliv1.WhoamiRequest]) (*connect.Response[cliv1.WhoamiResponse], error) {
	return connect.NewResponse(&cliv1.WhoamiResponse{OrgId: "org-1"}), nil
}

func runDoctorJSON(t *testing.T, args ...string) (report, error) {
	t.Helper()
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
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"doctor", "-o", "json"}, args...))
	runErr := root.Execute()
	var got report
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("json output: %v\n%s", err, output.String())
	}
	return got, runErr
}

func checkByName(t *testing.T, got report, name string) check {
	t.Helper()
	for _, item := range got.Checks {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("no %q check in %+v", name, got.Checks)
	return check{}
}

func TestDoctorPassesLoginForAnAPIKey(t *testing.T) {
	mux := http.NewServeMux()
	cliPath, cliHandler := cliconnect.NewCLIServiceHandler(doctorAPIKeyCLIHandler{})
	providerPath, providerHandler := providersconnect.NewProvidersServiceHandler(doctorProviderHandler{})
	gatewayPath, gatewayHandler := gatewayconnect.NewGatewayServiceHandler(doctorGatewayHandler{})
	mux.Handle(cliPath, cliHandler)
	mux.Handle(providerPath, providerHandler)
	mux.Handle(gatewayPath, gatewayHandler)
	server := httptest.NewServer(mux)
	defer server.Close()

	got, _ := runDoctorJSON(t, "--api-url", server.URL, "--api-key", "test-key")
	login := checkByName(t, got, "Login")
	if login.Status != "pass" || login.Detail != "using an API key" {
		t.Fatalf("Login check = %+v, want a pass for the API key", login)
	}
}

func TestDoctorReportsAMissingLoginOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_API_URL", "")

	got, err := runDoctorJSON(t)
	if err != errChecksFailed {
		t.Fatalf("Execute() error = %v, want %v", err, errChecksFailed)
	}
	failures := 0
	for _, item := range got.Checks {
		if item.Status == "fail" {
			failures++
		}
	}
	if failures != 1 || checkByName(t, got, "Login").Status != "fail" {
		t.Fatalf("want exactly one failure, on Login: %+v", got.Checks)
	}
	for _, name := range []string{"API reachability", "Providers", "Model routing"} {
		if item := checkByName(t, got, name); item.Status != "skip" || item.Fix != "" {
			t.Fatalf("%s check = %+v, want a skip with no fix", name, item)
		}
	}
}

func TestNormalizeVersionAcceptsOnlyReleases(t *testing.T) {
	for value, want := range map[string]string{
		"v0.1.45":               "v0.1.45",
		"0.1.45":                "v0.1.45",
		"v0.1.45-12-gabc1234":   "",
		"v0.2.0-rc.1":           "",
		"prod/20261111T193253Z": "",
		"abc1234":               "",
		"":                      "",
	} {
		if got := normalizeVersion(value); got != want {
			t.Errorf("normalizeVersion(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestDoctorNamesTheUpgradeCommandWhenBehind(t *testing.T) {
	previousLatest, previousCurrent, previousUpgrade := latestVersion, currentVersion, upgradeCommand
	latestVersion = func(context.Context) (string, error) { return "v1.2.4", nil }
	currentVersion = func() string { return "v1.2.3" }
	upgradeCommand = func() string { return "brew upgrade everstacklabs/tap/evs" }
	t.Cleanup(func() {
		latestVersion, currentVersion, upgradeCommand = previousLatest, previousCurrent, previousUpgrade
	})

	got := checkVersion(context.Background())
	if got.Status != "warn" || got.Fix != "Run `brew upgrade everstacklabs/tap/evs`." {
		t.Fatalf("version check = %+v, want a warning naming the brew upgrade", got)
	}
}
