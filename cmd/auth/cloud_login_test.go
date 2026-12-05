package auth

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"github.com/creack/pty"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1/authconnect"
	cliv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
	controlplanev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/controlplane/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/controlplane/v1/controlplaneconnect"
)

const cloudTestOrgID = "1f69f892-b2cd-43a6-bfc7-c4a13246306e"

func cloudLoginTestToken(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_NO_BROWSER", "true")
	return "eyJhbGciOiJIUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(
		[]byte(`{"organization_id":"`+cloudTestOrgID+`","organization_slug":"example-org"}`),
	) + ".fixture"
}

func TestFirstLoginDiscoversCloudInstance(t *testing.T) {
	token := cloudLoginTestToken(t)
	gateway, gatewayCalls := startInstanceStub(t, token)
	cloud := startCloudStub(t, token, []*controlplanev1.GatewayInstance{{
		Slug: "prod", GatewayUrl: gateway.URL, Status: controlplanev1.InstanceStatus_INSTANCE_STATUS_RUNNING,
	}})
	t.Setenv("EVS_CLOUD_URL", " "+cloud.URL+"/ ")

	var out strings.Builder
	cmd := New()
	cmd.SetArgs([]string{"login"})
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("login: %v", err)
	}
	if gatewayCalls.Load() != 1 {
		t.Fatal("expected one call to instance Whoami")
	}
	if strings.Contains(out.String(), token) {
		t.Fatal("login output contains the access token")
	}
	if !strings.Contains(out.String(), cloud.URL+"/device?code=ABCD-EFGH") {
		t.Fatal("login output is missing the cloud verification URL and code")
	}
	if !strings.Contains(out.String(), "Logged in as owner@example.com (whoami-org) on prod") {
		t.Fatal("login output is missing the instance and identity")
	}
	cfg, err := clicfg.Load()
	if err != nil {
		t.Fatal(err)
	}
	if active := cfg.ActiveCtx(); active.APIURL != gateway.URL || active.OrgSlug != "whoami-org" {
		t.Fatalf("saved context = %+v, want gateway and organization from Whoami", active)
	}
	saved, err := credentials.Load(cfg.ActiveContext)
	if err != nil {
		t.Fatal(err)
	}
	if saved.AccessToken != token || saved.APIKey != "" || saved.OrgID != cloudTestOrgID ||
		saved.OrgSlug != "whoami-org" || saved.UserID != "user-1" || saved.Email != "owner@example.com" ||
		saved.CloudURL == "" || saved.CloudURL != clicfg.CloudURL() {
		t.Fatal("saved credentials do not match the device token and Whoami identity")
	}
}

func TestCloudLoginSelectsOnlyListedRunningInstances(t *testing.T) {
	run := controlplanev1.InstanceStatus_INSTANCE_STATUS_RUNNING
	pause := controlplanev1.InstanceStatus_INSTANCE_STATUS_PAUSED
	stop := controlplanev1.InstanceStatus_INSTANCE_STATUS_STOPPED
	provision := controlplanev1.InstanceStatus_INSTANCE_STATUS_PROVISIONING
	for _, scenario := range []struct {
		name        string
		prod        bool
		staging     bool
		selector    string
		interactive bool
		want        string
		wantErrors  []string
	}{
		{name: "zero available", wantErrors: []string{"No running instance in example-org. Create one at "}},
		{name: "filters paused, stopped, provisioning and empty URL", prod: true, want: "prod"},
		{name: "several non-interactive", prod: true, staging: true, wantErrors: []string{"prod, staging", "--instance <slug>"}},
		{name: "several at a terminal", prod: true, staging: true, interactive: true, want: "staging"},
		{name: "case insensitive slug", prod: true, staging: true, selector: "STAGING", want: "staging"},
		{name: "gateway host", prod: true, staging: true, selector: "@host", want: "staging"},
		{name: "unlisted target", prod: true, staging: true, selector: "https://unlisted.invalid", wantErrors: []string{"is unavailable", "prod, staging"}},
		{name: "paused target", prod: true, selector: "paused", wantErrors: []string{"Available instances are prod"}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			token := cloudLoginTestToken(t)
			prod, prodCalls := startInstanceStub(t, token)
			staging, stagingCalls := startInstanceStub(t, token)
			inactive, inactiveCalls := startInstanceStub(t, token)
			instances := []*controlplanev1.GatewayInstance{
				{Slug: "paused", GatewayUrl: inactive.URL, Status: pause},
				{Slug: "stopped", GatewayUrl: inactive.URL, Status: stop},
				{Slug: "provisioning", GatewayUrl: inactive.URL, Status: provision},
				{Slug: "empty", Status: run},
			}
			if scenario.prod {
				instances = append(instances, &controlplanev1.GatewayInstance{Slug: "prod", GatewayUrl: prod.URL, Status: run})
			}
			if scenario.staging {
				instances = append(instances, &controlplanev1.GatewayInstance{Slug: "staging", GatewayUrl: staging.URL, Status: run})
			}
			cloud := startCloudStub(t, token, instances)
			t.Setenv("EVS_CLOUD_URL", cloud.URL)

			cmd := New()
			cmd.SetIn(strings.NewReader(""))
			cmd.SetOut(io.Discard)
			var prompts strings.Builder
			cmd.SetErr(&prompts)
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			args := []string{"login"}
			if scenario.selector != "" {
				selector := scenario.selector
				if selector == "@host" {
					parsed, err := url.Parse(staging.URL)
					if err != nil {
						t.Fatal(err)
					}
					selector = parsed.Host
				}
				// The explicit selector takes precedence over any configured target.
				t.Setenv("EVS_API_URL", inactive.URL)
				args = append(args, "--instance", selector)
			}
			if scenario.interactive {
				master, terminal, err := pty.Open()
				if err != nil {
					t.Skipf("pseudo-terminal unavailable: %v", err)
				}
				t.Cleanup(func() { _ = master.Close(); _ = terminal.Close() })
				if _, err := io.WriteString(master, "2\n"); err != nil {
					t.Fatal(err)
				}
				cmd.SetIn(terminal)
			}
			cmd.SetArgs(args)
			err := cmd.Execute()
			if scenario.want == "" {
				if err == nil || strings.Contains(err.Error(), token) {
					t.Fatal("expected an error that does not disclose the token")
				}
				for _, part := range scenario.wantErrors {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("login error = %v, want %q", err, part)
					}
				}
				if scenario.name == "zero available" && !strings.Contains(err.Error(), cloud.URL+".") {
					t.Errorf("login error = %v, want cloud URL", err)
				}
			} else if err != nil {
				t.Fatalf("login: %v", err)
			}
			if scenario.interactive && (!strings.Contains(prompts.String(), "1. prod") || !strings.Contains(prompts.String(), "2. staging")) {
				t.Error("expected a numbered list of selectable instances")
			}
			cfg, err := clicfg.Load()
			if err != nil {
				t.Fatal(err)
			}
			wantURL := map[string]string{"prod": prod.URL, "staging": staging.URL}[scenario.want]
			if cfg.ActiveCtx().APIURL != wantURL {
				t.Errorf("saved endpoint = %q, want %q", cfg.ActiveCtx().APIURL, wantURL)
			}
			for _, candidate := range []struct {
				slug  string
				calls int32
			}{{"prod", prodCalls.Load()}, {"staging", stagingCalls.Load()}, {"inactive", inactiveCalls.Load()}} {
				wantCalls := int32(0)
				if candidate.slug == scenario.want {
					wantCalls = 1
				}
				if candidate.calls != wantCalls {
					t.Errorf("%s gateway received %d calls, want %d", candidate.slug, candidate.calls, wantCalls)
				}
			}
		})
	}
}

type cloudLoginStub struct {
	authconnect.UnimplementedAuthServiceHandler
	controlplaneconnect.UnimplementedControlPlaneServiceHandler
	t         *testing.T
	token     string
	instances []*controlplanev1.GatewayInstance
}

func startCloudStub(t *testing.T, token string, instances []*controlplanev1.GatewayInstance) *httptest.Server {
	t.Helper()
	stub := cloudLoginStub{t: t, token: token, instances: instances}
	mux := http.NewServeMux()
	path, handler := authconnect.NewAuthServiceHandler(stub)
	mux.Handle(path, handler)
	path, handler = controlplaneconnect.NewControlPlaneServiceHandler(stub)
	mux.Handle(path, handler)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected cloud request: %s", r.URL.Path)
		http.NotFound(w, r)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func (h cloudLoginStub) CreateDeviceAuthorization(_ context.Context, req *connect.Request[authv1.CreateDeviceAuthorizationRequest]) (*connect.Response[authv1.CreateDeviceAuthorizationResponse], error) {
	if req.Msg.GetClientId() != "evs-cli" || req.Msg.GetScope() != "cli:full" {
		h.t.Error("unexpected device authorization client ID or scope")
	}
	if req.Header().Get("Authorization") != "" {
		h.t.Error("device authorization should be unauthenticated")
	}
	return connect.NewResponse(&authv1.CreateDeviceAuthorizationResponse{
		DeviceCode: "test-device-code", UserCode: "ABCD-EFGH", VerificationUri: "/device", Interval: 1,
	}), nil
}

func (h cloudLoginStub) ExchangeDeviceCode(_ context.Context, req *connect.Request[authv1.ExchangeDeviceCodeRequest]) (*connect.Response[authv1.ExchangeDeviceCodeResponse], error) {
	if req.Msg.GetClientId() != "evs-cli" || req.Msg.GetDeviceCode() != "test-device-code" {
		h.t.Error("unexpected device exchange request")
	}
	return connect.NewResponse(&authv1.ExchangeDeviceCodeResponse{Status: "authorized", AccessToken: h.token}), nil
}

func (h cloudLoginStub) ListInstances(_ context.Context, req *connect.Request[controlplanev1.ListInstancesRequest]) (*connect.Response[controlplanev1.ListInstancesResponse], error) {
	if req.Header().Get("Authorization") != "Bearer "+h.token || req.Msg.GetOrganizationId() != cloudTestOrgID {
		h.t.Error("expected the device bearer and its organization ID on ListInstances")
	}
	return connect.NewResponse(&controlplanev1.ListInstancesResponse{Instances: h.instances}), nil
}

type cloudWhoamiStub struct {
	cliconnect.UnimplementedCLIServiceHandler
	t     *testing.T
	token string
}

func (h cloudWhoamiStub) Whoami(_ context.Context, req *connect.Request[cliv1.WhoamiRequest]) (*connect.Response[cliv1.WhoamiResponse], error) {
	if req.Header().Get("Authorization") != "Bearer "+h.token {
		h.t.Error("instance Whoami did not receive the device bearer")
	}
	return connect.NewResponse(&cliv1.WhoamiResponse{
		UserId: "user-1", OrgId: cloudTestOrgID, OrgSlug: "whoami-org", Email: "owner@example.com",
	}), nil
}

func startInstanceStub(t *testing.T, token string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	path, handler := cliconnect.NewCLIServiceHandler(cloudWhoamiStub{t: t, token: token})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server, &calls
}
