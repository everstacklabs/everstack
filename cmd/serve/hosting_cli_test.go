package serve

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	cli "github.com/everstacklabs/everstack/internal/api/grpc/cli/v1"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
)

func TestCLIMachineProcedures(t *testing.T) {
	s := cli.NewCLIServer(nil)
	methods := s.FileDescriptor().Services().ByName("CLIService").Methods()
	var routes []string
	for i := 0; i < methods.Len(); i++ {
		method := methods.Get(i)
		rule := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule)
		require.NotNil(t, rule)
		require.Empty(t, rule.AdditionalBindings)
		field := rule.ProtoReflect().WhichOneof(rule.ProtoReflect().Descriptor().Oneofs().ByName("pattern"))
		routes = append(routes, string(method.Name())+" "+strings.ToUpper(string(field.Name()))+" "+rule.ProtoReflect().Get(field).String())
	}
	require.Equal(t, `Whoami GET /v1/cli/whoami
PushConfig POST /v1/cli/configs
ListConfigs GET /v1/cli/configs
GetConfig GET /v1/cli/configs/{config_id}
DeleteConfig DELETE /v1/cli/configs/{config_id}
CreateSandbox POST /v1/cli/sandboxes
ListSandboxes GET /v1/cli/sandboxes
StopSandbox POST /v1/cli/sandboxes/{sandbox_id}:stop`, strings.Join(routes, "\n"))
}

func TestHostingCLIStop(t *testing.T) {
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "true")
	policy, org, tokens := hostingPolicy(t)
	h := hostingFixture(t)
	h.productionPool(t)
	s := cli.NewCLIServer(h.store.DB, tokens)
	s.SetSandboxManager(h.manager)
	s.SetAuthorizationDB(policy)
	s.SetEntryAuthorizationDB(policy)
	_, handler := s.RegisterConnectServer()
	stop := func(ctx context.Context, id, token string, want int) {
		t.Helper()
		_, err := h.store.DB.Exec(`UPDATE sandbox_instances SET desired_state='running',lifecycle_state='running' WHERE id=$1`, id)
		require.NoError(t, err)
		r := httptest.NewRequestWithContext(ctx, "POST", cliconnect.CLIServiceStopSandboxProcedure, strings.NewReader(`{"sandboxId":"`+id+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Connect-Protocol-Version", "1")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.Equal(t, want, w.Code, w.Body.String())
		var state string
		require.NoError(t, h.store.DB.Get(&state, `SELECT desired_state FROM sandbox_instances WHERE id=$1`, id))
		require.Equal(t, want == 200, state == "sleeping")
	}
	for _, actor := range hostingCallers {
		t.Run(actor.name, func(t *testing.T) {
			ctx := actor.context(t.Context(), "one")
			if actor.name == "key" {
				ctx = contextkeys.WithUserID(ctx, "apikey:cli")
			}
			for _, id := range []string{"one-main", "one-peer"} {
				stop(ctx, id, "", wantAccess(actor.production, 200))
			}
		})
	}
	member := hostingCallers[2].context(t.Context(), "one")
	stop(member, "one-spare", "", 200)
	stop(member, "two-main", "", 404)
	// Device tokens name the organization. Instance-scoped policy must
	// check the verified instance, including for a mixed-credential call.
	instances := map[string]*sandbox.Instance{}
	for _, id := range []string{"one-main", "one-peer"} {
		instances[id] = &sandbox.Instance{ID: id, InstanceID: "one", Config: sandbox.InstanceConfig{TenantID: org, SessionID: "session-" + id}}
	}
	h.manager.SeedLiveInstancesForTest(instances)
	ctx := contextkeys.WithRequestInstanceScope(contextkeys.WithTenantID(t.Context(), "one"), contextkeys.RequestInstanceScope{OrganizationID: org, InstanceID: "one"})
	for _, role := range []string{"owner", "admin", "member", "viewer"} {
		user := uuid.NewString()
		_, err := policy.Exec(`INSERT INTO everstack.organization_members VALUES($1,$2,$3)`, user, org, role)
		require.NoError(t, err)
		token, err := tokens.Issue(deviceauth.Identity{UserID: user, OrganizationID: org, InstanceID: "one", ClientID: "evs-cli"})
		require.NoError(t, err)
		for id := range instances {
			stop(ctx, id, token, wantAccess(role == "owner" || role == "admin", 200))
			if role == "member" {
				stop(hostingCallers[0].context(ctx, "one"), id, token, 403)
			}
		}
		if role == "member" {
			_, err = h.store.DB.Exec(`ALTER TABLE hosting_placements RENAME TO offline_placements`)
			require.NoError(t, err)
			stop(ctx, "one-main", token, 503)
			h.manager.SetProductionPolicy(nil)
			stop(ctx, "one-main", token, 200)
			h.manager.SetProductionPolicy(h.store)
			_, err = h.store.DB.Exec(`ALTER TABLE offline_placements RENAME TO hosting_placements`)
			require.NoError(t, err)
		}
	}
}
