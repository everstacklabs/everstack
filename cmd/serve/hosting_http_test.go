package serve

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentsv1 "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

type hostingCaller struct {
	name, role                      string
	read, write, production, remove bool
}

var hostingCallers = []hostingCaller{
	{"owner", "owner", true, true, true, true},
	{"admin", "admin", true, true, true, true},
	{"member", "member", true, true, false, false},
	{"viewer", "viewer", true, false, false, false},
	{"key", "", false, false, false, false},
	{"cli-admin", "admin", true, true, true, true},
	{"cli-member", "member", true, true, false, false},
	{"restricted-admin", "admin", true, true, true, false},
}

func (c hostingCaller) context(ctx context.Context, tenant string) context.Context {
	ctx = contextkeys.WithTenantID(ctx, tenant)
	if c.name == "key" {
		return contextkeys.WithAuthenticatedAPIKey(ctx, tenant, "key")
	}
	ctx = contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(ctx, "user"))
	ctx = contextkeys.WithUserRole(ctx, "owner")
	ctx = entryaccess.WithTarget(ctx, entryaccess.Target{InstanceID: tenant, OrganizationID: "org"})
	if strings.HasPrefix(c.name, "cli-") {
		ctx = deviceauth.WithVerifiedLogin(ctx, deviceauth.Login{UserID: "user", InstanceID: tenant, OrganizationID: "org",
			IssuedAt: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Hour)})
	}
	perms := access.Set{"sandboxes.read": {}, "sandboxes.view": {}}
	if c.write {
		perms["sandboxes.write"] = struct{}{}
	}
	if c.name != "restricted-admin" && c.write {
		perms["sandboxes.delete"] = struct{}{}
	}
	return entryaccess.WithDecision(ctx, entryaccess.Decision{
		UserID: "user", InstanceID: tenant, OrgID: "org", Role: c.role, Mode: entryaccess.Enforce,
		Known: true, Allowed: true, Perms: perms,
	})
}

type hostingHTTP struct {
	http.Handler
	store   *projects.Store
	apps    *apps.Service
	server  *agentsv1.Server
	manager *sandbox.SandboxManager
	// stopUsage is nil unless the fixture enabled the usage gate.
	stopUsage func(context.Context) error
	// stopScopes is nil unless the fixture enabled the scoped-read gate.
	stopScopes func(context.Context) error
}

type hostingTransport struct{ sandbox.ReleaseTransport }

func (hostingTransport) ReleaseTransportEnabled() bool { return true }

type hostingDriver struct{ appservices.Driver }
type hostingPort string

func (addr hostingPort) DialPort(ctx context.Context, _ string, _ int) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp", string(addr))
}

func hostingFixture(t *testing.T) *hostingHTTP {
	t.Helper()
	return hostingFixtureWithTokens(t, nil, nil)
}

func hostingFixtureWithTokens(t *testing.T, tokens *deviceauth.TokenManager, policy *sqlx.DB) *hostingHTTP {
	t.Helper()
	return hostingFixtureWithUsage(t, tokens, policy, nil)
}

// hostingFixtureWithUsage wires the usage gate exactly as startAPI does. A
// nil set is the default gate-off gateway.
func hostingFixtureWithUsage(t *testing.T, tokens *deviceauth.TokenManager, policy *sqlx.DB, usage projects.Instances) *hostingHTTP {
	t.Helper()
	return hostingFixtureOn(t, tokens, policy, usage, nil)
}

// hostingFixtureOn lets a test swap the migrated pool before anything uses
// it, for example for a pool that records every statement.
func hostingFixtureOn(t *testing.T, tokens *deviceauth.TokenManager, policy *sqlx.DB, usage projects.Instances, pool func(*sqlx.DB) *sqlx.DB) *hostingHTTP {
	t.Helper()
	return hostingFixtureScoped(t, tokens, policy, usage, nil, pool)
}

// hostingFixtureScoped also wires the scoped-read gate as startAPI does. A
// nil scopes set is the default gate-off gateway.
// fixtureDeployments is the Deployments nav set the next fixture wires. Tests
// that set it do not run in parallel.
var fixtureDeployments hostingDeployments

func hostingFixtureScoped(t *testing.T, tokens *deviceauth.TokenManager, policy *sqlx.DB, usage, scoped projects.Instances, pool func(*sqlx.DB) *sqlx.DB) *hostingHTTP {
	t.Helper()
	db := migratedpg.New(t, "hosting_http")
	if pool != nil {
		db = pool(db)
	}
	guest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	t.Cleanup(guest.Close)
	listed := projects.Instances{"one": {}, "two": {}}
	// A test on a real instance id lists it for Deployments only.
	for id := range fixtureDeployments.instances {
		listed[id] = struct{}{}
	}
	store := &projects.Store{Instances: listed, DB: db, Domain: previewurl.Config{BaseDomain: "preview.test", TLSEnabled: true}}
	cipher, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("x", 32)}, "", false)
	require.NoError(t, err)
	svc := &apps.Service{DB: db, Domain: store.Domain, Projects: store, Transport: hostingTransport{}, Cipher: cipher,
		Dialer: hostingPort(guest.Listener.Addr().String()), Workers: true, AllowVariables: canManageAppVariables,
		Databases: &appservices.Manager{DB: db, Cipher: cipher, Driver: hostingDriver{}, Tenant: "one", Limit: 4, StorageGiB: 1,
			Authorize: appServicePermission, CheckAccess: func(context.Context, string) (bool, error) { return true, nil }}}
	mgr := &sandbox.SandboxManager{}
	live := make(map[string]*sandbox.Instance)
	for _, tenant := range []string{"one", "two"} {
		for _, name := range []string{"main", "peer", "spare"} {
			id := tenant + "-" + name
			live[id] = &sandbox.Instance{ID: id, Backend: "firecracker-agent", LifecycleState: sandbox.LifecycleRunning,
				Config: sandbox.InstanceConfig{TenantID: tenant, SessionID: id}}
			_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,
 desired_state,workspace_incarnation,workspace_run_id,config)
 VALUES ($1::text,$1::text,'backend',$2,'firecracker-agent','image','running','running','inc-'||$1,'run-'||$1,
 jsonb_build_object('owner_run_id','runner-'||$1))`, id, tenant)
			require.NoError(t, err)
		}
	}
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_app_services(id,tenant_id,kind,name,credential,volume_uid,status)
 SELECT gen_random_uuid()::text,tenant,'postgres','store','DO_NOT_RETURN','uid-'||tenant,'ready' FROM unnest(ARRAY['one','two']) tenant`)
	// Startup order: the ledger listens before the manager gets its database.
	ledger := listenHostingUsage(mgr, db, usage)
	mgr.SetDBForTest(db)
	mgr.SeedLiveInstancesForTest(live)
	mgr.SetReleaseAccess(canManageAppVariables)
	agents := agentsv1.CreateServer()
	agents.SetSandboxManager(mgr)
	agents.SetSandboxApps(svc)
	rawTenantVerified := func(h http.HandlerFunc) http.Handler {
		return withRawDeviceTokenAuth(agents.RequireVerifiedTenant(h), tokens, policy, policy)
	}
	rawSandboxOwned := func(h http.HandlerFunc) http.Handler {
		return withRawDeviceTokenAuth(agents.RequireSandboxOwnership(h), tokens, policy, policy)
	}
	router := mux.NewRouter()
	register := func(pattern, method, permission string, h *http.Handler, instances projects.Instances) {
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*h).ServeHTTP(w, r) })
		router.Handle(pattern, withRawInstancePermission(policy, pattern, permission, next, instances)).Methods(method)
	}
	sets := hostingRouteInstances(store.Instances, store.Instances, usage)
	sets["scopes"] = scoped
	sets["deployments"] = fixtureDeployments.instances
	sets["deployments_pages"] = fixtureDeployments.pages
	sets["personal"] = fixtureDeployments.personal
	bindHosting := registerHostingRoutes(agentsv1.NewHostingRoutes(), sets, register)
	bindHosting(agents, rawTenantVerified, rawSandboxOwned)
	var stopUsage func(context.Context) error
	if len(usage) > 0 {
		agents.HostingPrices = pricing.NewCache(db)
		require.NoError(t, agents.HostingPrices.Reload(t.Context()))
	}
	stopUsage, err = installHostingUsage(t.Context(), agents, svc, ledger, nil, agents.HostingPrices, usage, func(err error) { t.Log(err) })
	require.NoError(t, err)
	if stopUsage != nil {
		t.Cleanup(func() { require.NoError(t, stopUsage(context.Background())) })
	}
	stopScopes, err := installHostingScopes(t.Context(), agents, svc, scoped, fixtureDeployments)
	require.NoError(t, err)
	if stopScopes != nil {
		t.Cleanup(func() { require.NoError(t, stopScopes(context.Background())) })
	}
	database := rawTenantVerified(agents.HandleAppServices)
	registerDatabaseRoutes(func(pattern, method, permission string, h *http.Handler) {
		register(pattern, method, permission, h, store.Instances)
	}, &database)
	return &hostingHTTP{Handler: router, store: store, apps: svc, server: agents, manager: mgr, stopUsage: stopUsage, stopScopes: stopScopes}
}

func (h *hostingHTTP) call(t *testing.T, ctx context.Context, method, path, body string, want int, headers ...string) string {
	t.Helper()
	r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Tenant-ID", "other")
	r.Header.Set("X-User-Role", "owner")
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equalf(t, want, w.Code, "%s %s: %s", method, path, w.Body.String())
	if strings.HasPrefix(path, "/v1/hosting/") {
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	}
	require.NotContains(t, w.Body.String(), "DO_NOT_RETURN")
	return w.Body.String()
}

func (h *hostingHTTP) create(t *testing.T, tenant string) projects.Project {
	t.Helper()
	p, err := h.store.Create(t.Context(), tenant, "user", "shop-"+tenant, "Shop")
	require.NoError(t, err)
	return p
}

func (h *hostingHTTP) place(t *testing.T, tenant string, p projects.Project) projects.Placed {
	t.Helper()
	in := projects.Placement{Revision: p.Revision, Name: "Web", Slug: "web", SandboxID: tenant + "-main"}
	v, err := h.store.Place(t.Context(), tenant, p.ID, p.ProductionID, in)
	var review *projects.AutomationConflict
	if errors.As(err, &review) {
		in.AutomationFingerprint = review.Fingerprint
		v, err = h.store.Place(t.Context(), tenant, p.ID, p.ProductionID, in)
	}
	require.NoError(t, err)
	return v
}

func wantAccess(allowed bool, success int) int {
	if allowed {
		return success
	}
	return http.StatusForbidden
}
