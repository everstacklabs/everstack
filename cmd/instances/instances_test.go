package instances

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	cliv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
	controlplanev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/controlplane/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/controlplane/v1/controlplaneconnect"
	"github.com/spf13/cobra"
)

const testOrgID = "a3941426-a976-4af2-837b-ae3dc1b5fec1"

func runInstancesCommand(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"instances"}, args...))
	err := root.Execute()
	return out.String(), err
}

func TestInstancesListsAndSwitchesUsingSavedToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_OUTPUT", "")
	t.Setenv("EVS_API_URL", "https://override.invalid")
	t.Setenv("EVS_API_KEY", "ignored-override")
	cfg := &clicfg.Config{
		ActiveContext: "cloud",
		Contexts: map[string]clicfg.Context{
			"cloud": {APIURL: "https://prod.example.invalid/", OrgSlug: "example", Workspace: "kept"},
			"other": {APIURL: "https://other.example.invalid"},
		},
	}
	if err := clicfg.Save(cfg); err != nil {
		t.Fatal(err)
	}

	encode := base64.RawURLEncoding.EncodeToString
	token := encode([]byte(`{"alg":"HS256"}`)) + "." + encode([]byte(`{"organization_id":"`+testOrgID+`"}`)) + ".fixture"
	stub := &gatewayStub{t: t, token: token}
	path, handler := cliconnect.NewCLIServiceHandler(stub)
	gateway := startStub(t, path, handler)
	instances := []*controlplanev1.GatewayInstance{
		{Slug: "prod", GatewayUrl: cfg.ActiveCtx().APIURL, Status: controlplanev1.InstanceStatus_INSTANCE_STATUS_RUNNING, Region: "eu"},
		{Slug: "staging", GatewayUrl: gateway.URL, Status: controlplanev1.InstanceStatus_INSTANCE_STATUS_RUNNING, Region: "americas"},
		{Slug: "paused", GatewayUrl: "https://paused.example.invalid", Status: controlplanev1.InstanceStatus_INSTANCE_STATUS_PAUSED, Region: "eu"},
	}
	path, handler = controlplaneconnect.NewControlPlaneServiceHandler(cloudStub{t: t, token: token, instances: instances})
	cloud := startStub(t, path, handler)
	// The token goes back to the cloud that issued it, not to EVS_CLOUD_URL.
	t.Setenv("EVS_CLOUD_URL", "https://unused-cloud.invalid")
	saved := credentials.Token{AccessToken: token, OrgID: testOrgID, OrgSlug: "example", CloudURL: cloud.URL}
	if err := credentials.Save(cfg.ActiveContext, saved); err != nil {
		t.Fatal(err)
	}

	table, err := runInstancesCommand(t, "list")
	if err != nil {
		t.Fatal(err)
	}
	activeMarked := false
	for _, line := range strings.Split(table, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "*" && fields[1] == "prod" {
			activeMarked = true
		}
	}
	if !strings.Contains(table, "ACTIVE") || !activeMarked ||
		!strings.Contains(table, "paused") || !strings.Contains(table, "americas") {
		t.Fatal("table is missing the active instance, an instance status, or a region")
	}
	data, err := runInstancesCommand(t, "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Instances []instanceView `json:"instances"`
	}
	if err := json.Unmarshal([]byte(data), &result); err != nil {
		t.Fatal("list did not return valid JSON")
	}
	if len(result.Instances) != 3 || !result.Instances[0].Active || result.Instances[1].Active ||
		result.Instances[2].Status != "paused" || result.Instances[1].URL != gateway.URL {
		t.Fatal("JSON is missing instance details or has the wrong active instance")
	}
	yaml, err := runInstancesCommand(t, "list", "-o", "yaml")
	if err != nil || !strings.Contains(yaml, "slug: staging") {
		t.Fatal("list did not return YAML containing the staging instance")
	}
	if strings.Contains(table, token) || strings.Contains(data, token) || strings.Contains(yaml, token) {
		t.Fatal("list output contains the access token")
	}
	if stub.whoamiCalls.Load() != 0 {
		t.Fatal("list contacted an instance")
	}

	if _, err := runInstancesCommand(t, "use", "paused"); err == nil || !strings.Contains(err.Error(), "prod, staging") {
		t.Fatalf("use paused: expected a refusal with available running slugs, got %v", err)
	}
	if stub.whoamiCalls.Load() != 0 {
		t.Fatal("refused selection contacted an instance")
	}

	resultText, err := runInstancesCommand(t, "use", "STAGING")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resultText, "Switched to staging") || stub.whoamiCalls.Load() != 1 {
		t.Fatal("switch did not report and validate the selected instance")
	}
	current, err := clicfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	if active := current.ActiveCtx(); active.APIURL != gateway.URL || active.OrgSlug != "whoami-org" || active.Workspace != "kept" ||
		current.Contexts["other"] != cfg.Contexts["other"] {
		t.Fatal("switch did not update only the active context's endpoint and organization")
	}
	credential, err := credentials.Load(current.ActiveContext)
	if err != nil {
		t.Fatal(err)
	}
	if credential != saved {
		t.Fatal("switch changed the saved credential")
	}
}

func TestInstancesRequiresSavedAccessToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_OUTPUT", "")
	cloud := startStub(t, "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("cloud called without a saved access token")
		http.NotFound(w, r)
	}))
	t.Setenv("EVS_CLOUD_URL", cloud.URL)
	for _, token := range []credentials.Token{{}, {APIKey: "test-api-key"}} {
		if err := credentials.Save("default", token); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"list"}, {"use", "prod"}} {
			if _, err := runInstancesCommand(t, args...); err == nil || err.Error() != "Run evs auth login first." {
				t.Errorf("instances %v returned %v", args, err)
			}
		}
	}
}

func TestInstancesRefusesTokenFromInstanceLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_OUTPUT", "")
	cloud := startStub(t, "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("an instance login token was sent to the cloud")
		http.NotFound(w, r)
	}))
	t.Setenv("EVS_CLOUD_URL", cloud.URL)
	if err := credentials.Save("default", credentials.Token{AccessToken: "self-hosted-token", OrgID: testOrgID}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"list"}, {"use", "prod"}} {
		if _, err := runInstancesCommand(t, args...); err == nil || !strings.Contains(err.Error(), "not signed in through Everstack Cloud") {
			t.Errorf("instances %v returned %v", args, err)
		}
	}
}

type cloudStub struct {
	controlplaneconnect.UnimplementedControlPlaneServiceHandler
	t         *testing.T
	token     string
	instances []*controlplanev1.GatewayInstance
}

func (h cloudStub) ListInstances(_ context.Context, req *connect.Request[controlplanev1.ListInstancesRequest]) (*connect.Response[controlplanev1.ListInstancesResponse], error) {
	if req.Header().Get("Authorization") != "Bearer "+h.token || req.Header().Get("x-evs-api-key") != "" ||
		req.Msg.GetOrganizationId() != testOrgID {
		h.t.Error("ListInstances did not use the saved bearer and its organization ID")
	}
	return connect.NewResponse(&controlplanev1.ListInstancesResponse{Instances: h.instances}), nil
}

type gatewayStub struct {
	cliconnect.UnimplementedCLIServiceHandler
	t           *testing.T
	token       string
	whoamiCalls atomic.Int32
}

func (h *gatewayStub) Whoami(_ context.Context, req *connect.Request[cliv1.WhoamiRequest]) (*connect.Response[cliv1.WhoamiResponse], error) {
	h.whoamiCalls.Add(1)
	if req.Header().Get("Authorization") != "Bearer "+h.token {
		h.t.Error("Whoami did not receive the saved bearer")
	}
	return connect.NewResponse(&cliv1.WhoamiResponse{UserId: "user-1", OrgId: testOrgID, OrgSlug: "whoami-org"}), nil
}

func startStub(t *testing.T, path string, handler http.Handler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, path) {
			t.Errorf("unexpected RPC %s", r.URL.Path)
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}
