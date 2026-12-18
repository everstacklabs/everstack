package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	agentsv1 "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

const scopesRoot = hostingRoot + "/scopes/resolve"

func TestHostingScopesInstancesFromEnv(t *testing.T) {
	allowed := projects.Instances{"one": {}, "two": {}}
	for _, tc := range []struct {
		name, enabled, ids, canary string
		standby                    bool
		allowed                    projects.Instances
		want                       []string
		err                        string
	}{
		{name: "unset", ids: "one", allowed: allowed},
		{name: "off", enabled: "false", ids: "one", allowed: allowed},
		{name: "projects off", enabled: "true", ids: "one"},
		{name: "listed", enabled: "true", ids: " one ,", allowed: allowed, want: []string{"one"}},
		{name: "both", enabled: "true", ids: "two,one", allowed: allowed, want: []string{"one", "two"}},
		{name: "empty", enabled: "true", allowed: allowed, err: "EVS_HOSTING_SCOPES_INSTANCES"},
		{name: "wildcard", enabled: "true", ids: "*", allowed: allowed, err: "EVS_HOSTING_SCOPES_INSTANCES"},
		{name: "outside projects", enabled: "true", ids: "one,three", allowed: allowed, err: "subset"},
		{name: "canary listed", enabled: "true", ids: "one,two", canary: "two", allowed: allowed, want: []string{"two"}},
		{name: "canary unlisted", enabled: "true", ids: "one", canary: "two", allowed: allowed},
		{name: "standby", enabled: "true", ids: "one,two", standby: true, allowed: allowed},
		{name: "standby never fails startup", enabled: "true", ids: "*", standby: true, allowed: allowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVS_HOSTING_SCOPES_ENABLED", tc.enabled)
			t.Setenv("EVS_HOSTING_SCOPES_INSTANCES", tc.ids)
			t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", tc.canary)
			t.Setenv("EVS_SANDBOX_APP_WORKERS_ENABLED", map[bool]string{false: "true", true: ""}[tc.standby])
			got, err := hostingScopesInstancesFromEnv(tc.allowed)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			if tc.want == nil {
				require.Empty(t, got)
				return
			}
			require.Equal(t, tc.want, got.IDs())
		})
	}
}

// The default gateway, and every instance outside the scopes list on a
// gateway with the gate on, must answer exactly as master does: the
// router's 404 before any handler runs.
func TestHostingScopesGateOffMatchesMaster(t *testing.T) {
	stop, err := installHostingScopes(t.Context(), nil, nil, nil, hostingDeployments{})
	require.NoError(t, err)
	require.Nil(t, stop)

	off := hostingFixture(t)
	require.Nil(t, off.stopScopes)
	on := hostingFixtureScoped(t, nil, nil, nil, projects.Instances{"one": {}}, nil)
	require.NotNil(t, on.stopScopes)
	for _, h := range []*hostingHTTP{off, on} {
		for _, tenant := range []string{"one", "two"} {
			h.create(t, tenant)
		}
	}
	paths := []string{scopesRoot + "?project=shop-one", scopesRoot + "?project=shop-two", scopesRoot, scopesRoot + "?bogus=1"}
	for _, caller := range hostingCallers {
		for _, tenant := range []string{"one", "two", "unlisted"} {
			t.Run(caller.name+"/"+tenant, func(t *testing.T) {
				ctx := caller.context(t.Context(), tenant)
				master := answer(off, ctx, http.MethodGet, hostingRoot+"/scopes/never-registered")
				require.Equal(t, routerAnswer{Code: http.StatusNotFound, Body: "404 page not found\n",
					Type: "text/plain; charset=utf-8"}, master)
				for _, path := range paths {
					// Off, the route is not registered: master's answer, headers included.
					require.Equal(t, master, answer(off, ctx, http.MethodGet, path), path)
					// On, an unlisted instance gets the same 404 before dispatch,
					// headers included.
					if tenant != "one" {
						require.Equal(t, master, answer(on, ctx, http.MethodGet, path), path)
					}
				}
			})
		}
	}
	// Stopping twice is safe, as shutdown and test cleanup may both run it.
	require.NoError(t, on.stopScopes(t.Context()))
	require.NoError(t, on.stopScopes(t.Context()))
}

// With the gate on, the route runs through the real raw permission wrapper
// and verified-tenant authentication.
func TestHostingScopesResolveRoute(t *testing.T) {
	h := hostingFixtureScoped(t, nil, nil, nil, projects.Instances{"one": {}}, nil)
	p := h.create(t, "one")
	placed := h.place(t, "one", p)
	foreign := h.create(t, "two")
	gone, err := h.store.Create(t.Context(), "one", "user", "gone", "Gone")
	require.NoError(t, err)
	require.NoError(t, h.store.Delete(t.Context(), "one", gone.ID, projects.Removal{Revision: gone.Revision}))
	owner := hostingCallers[0].context(t.Context(), "one")

	var env string
	require.NoError(t, h.store.DB.GetContext(t.Context(), &env, `SELECT slug FROM hosting_environments WHERE tenant_id='one' AND id=$1`, p.ProductionID))

	body := h.call(t, owner, http.MethodGet, scopesRoot+"?project=shop-one", "", http.StatusOK)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	require.Equal(t, "/deployments/projects/shop-one", out["path"])
	require.Equal(t, map[string]any{"level": "project", "project_id": p.ID}, out["scope"])
	require.NotContains(t, body, "members")

	q := url.Values{"project": {p.ID}, "env": {env}, "kind": {placed.Kind}, "id": {placed.ComponentID}}
	body = h.call(t, owner, http.MethodGet, scopesRoot+"?"+q.Encode(), "", http.StatusOK)
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	require.Equal(t, "/deployments/projects/shop-one/"+env+"/services/web", out["path"])

	// Foreign, missing, deleted and malformed-but-valid ids share one answer.
	missing := h.call(t, owner, http.MethodGet, scopesRoot+"?project=nope", "", http.StatusNotFound)
	for _, query := range []url.Values{
		{"project": {foreign.ID}},
		{"project": {"shop-two"}},
		{"project": {gone.ID}},
		{"project": {"gone"}},
		{"project": {p.ID}, "env": {"nope"}},
		{"project": {p.ID}, "env": {env}, "kind": {placed.Kind}, "id": {"nope"}},
		{"project": {p.ID}, "env": {env}, "kind": {"bucket"}, "id": {placed.ComponentID}},
		{"project": {p.ID}, "env": {env}, "kind": {placed.Kind}},
		{"env": {env}},
	} {
		require.Equal(t, missing, h.call(t, owner, http.MethodGet, scopesRoot+"?"+query.Encode(), "", http.StatusNotFound), query.Encode())
	}

	for _, query := range []string{"?project=a&project=b", "?project=a&extra=1", "?project=", "?project=%zz", "?project=a%00b"} {
		h.call(t, owner, http.MethodGet, scopesRoot+query, "", http.StatusBadRequest)
	}

	// Only a person on the dashboard reads scopes: an API key, an agent hop
	// and an agent sandbox are refused before any lookup.
	for name, ctx := range map[string]context.Context{
		"key":           hostingCallers[4].context(t.Context(), "one"),
		"agent hop":     contextkeys.WithAgentHop(owner, 1),
		"agent sandbox": sandbox.WithAgentSandbox(owner),
	} {
		got := h.call(t, ctx, http.MethodGet, scopesRoot+"?project=shop-one", "", http.StatusForbidden)
		require.NotContains(t, got, p.ID, name)
	}
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(owner, method, scopesRoot+"?project=shop-one", nil))
		require.Equal(t, http.StatusMethodNotAllowed, w.Code, method)
		require.NotContains(t, w.Body.String(), p.ID)
	}
}

// productionHostingRouter builds the Hosting part of the gateway router as
// startAPI does: registerHostingRoutes, the raw instance permission check,
// device token authentication around the verified-tenant and sandbox-owner
// wrappers, and the UI catch-all (mountSPAFallback) last. The registrar and
// wrapper closures are repeated here, call for call, because two AST guards
// (TestOtherMachineEntryPoints, TestDirectSandboxHandlersRequireOwnership)
// pin them inside startAPI.
func productionHostingRouter(scoped projects.Instances) http.Handler {
	router := mux.NewRouter()
	server := agentsv1.CreateServer()
	all := projects.Instances{"one": {}, "two": {}}
	sets := hostingRouteInstances(all, all, nil)
	sets["scopes"] = scoped
	sandboxNotReady := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"sandbox not available"}`, http.StatusServiceUnavailable)
	})
	registerOptional := func(pattern, method, permission string, h *http.Handler, instances projects.Instances) {
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if handler := *h; handler != nil {
				handler.ServeHTTP(w, r)
			} else {
				sandboxNotReady.ServeHTTP(w, r)
			}
		})
		router.Handle(pattern, withRawInstancePermission(nil, pattern, permission, next, instances)).Methods(method)
	}
	bind := registerHostingRoutes(agentsv1.NewHostingRoutes(), sets, registerOptional)
	rawSandboxOwned := func(h http.HandlerFunc) http.Handler {
		return withRawDeviceTokenAuth(server.RequireSandboxOwnership(h), nil, nil, nil)
	}
	rawTenantVerified := func(h http.HandlerFunc) http.Handler {
		return withRawDeviceTokenAuth(server.RequireVerifiedTenant(h), nil, nil, nil)
	}
	bind(server, rawTenantVerified, rawSandboxOwned)
	mountSPAFallback(router)
	return router
}

type routerAnswer struct {
	Code                     int
	Body, Type, Cache, Allow string
}

func answer(h http.Handler, ctx context.Context, method, path string) routerAnswer {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, method, path, nil))
	return routerAnswer{Code: w.Code, Body: w.Body.String(), Type: w.Header().Get("Content-Type"),
		Cache: w.Header().Get("Cache-Control"), Allow: w.Header().Get("Allow")}
}

// Security L1: with the switch off, the gateway router answers the scopes
// paths exactly as it answers a path that was never registered, which is
// master's answer: every method, every caller, signed in or not.
func TestHostingScopesOffMatchesMasterOnGatewayRouter(t *testing.T) {
	off := productionHostingRouter(nil)
	on := productionHostingRouter(projects.Instances{"one": {}})
	callers := map[string]func(tenant string) context.Context{
		"unauthenticated": func(string) context.Context { return t.Context() },
	}
	for _, c := range hostingCallers {
		callers[c.name] = func(tenant string) context.Context { return c.context(t.Context(), tenant) }
	}
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions}
	differs := 0
	for name, ctxFor := range callers {
		for _, tenant := range []string{"one", "two", "unlisted"} {
			ctx := ctxFor(tenant)
			for _, method := range methods {
				for _, query := range []string{"", "?project=shop-one", "?bogus=1"} {
					master := answer(off, ctx, method, hostingRoot+"/scopes/never-registered"+query)
					got := answer(off, ctx, method, scopesRoot+query)
					require.Equal(t, master, got, "%s %s %s%s", name, tenant, method, query)
					if answer(on, ctx, method, scopesRoot+query) != master {
						differs++
					}
				}
			}
		}
	}
	// The same harness tells a registered route apart, so a regression in
	// the switch would fail above.
	require.Positive(t, differs)
}

// Security L2: with the switch off, a gateway that runs app workers still
// sweeps history past retention, without serving or registering anything.
func TestHostingScopesOffStillSweeps(t *testing.T) {
	t.Setenv("EVS_SANDBOX_APP_WORKERS_ENABLED", "")
	h := hostingFixture(t)
	require.Nil(t, h.stopScopes)
	t.Setenv("EVS_SANDBOX_APP_WORKERS_ENABLED", "true")
	stop, err := installHostingScopes(t.Context(), h.server, h.apps, nil, hostingDeployments{})
	require.NoError(t, err)
	require.NotNil(t, stop)
	t.Cleanup(func() { require.NoError(t, stop(context.Background())) })
	ctx := hostingCallers[0].context(t.Context(), "one")
	require.Equal(t, answer(h, ctx, http.MethodGet, hostingRoot+"/scopes/never-registered"),
		answer(h, ctx, http.MethodGet, scopesRoot+"?project=shop-one"))

	t.Setenv("EVS_SANDBOX_APP_WORKERS_ENABLED", "")
	standby, err := installHostingScopes(t.Context(), h.server, h.apps, nil, hostingDeployments{})
	require.NoError(t, err)
	require.Nil(t, standby, "standby and recovery gateways run nothing")
}

// The Phase 2 read routes follow the same switch: off, every new path
// answers as a path that was never registered; on, an instance outside the
// list gets that same 404 before any handler runs (unauthenticated callers
// name no instance, so they get 401 either way once the route exists).
func TestHostingScopeReadsOffMatchesMaster(t *testing.T) {
	off := productionHostingRouter(nil)
	on := productionHostingRouter(projects.Instances{"one": {}})
	paths := []string{"logs/list", "logs/count", "logs/stream", "instance-logs/list", "instance-logs/count",
		"activity/list", "metrics/series", "usage/list"}
	callers := map[string]func(tenant string) context.Context{
		"unauthenticated": func(string) context.Context { return t.Context() },
	}
	for _, c := range hostingCallers {
		callers[c.name] = func(tenant string) context.Context { return c.context(t.Context(), tenant) }
	}
	differs := 0
	for name, ctxFor := range callers {
		for _, tenant := range []string{"one", "two", "unlisted"} {
			ctx := ctxFor(tenant)
			for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
				master := answer(off, ctx, method, hostingRoot+"/scopes/never-registered")
				for _, p := range paths {
					path := hostingRoot + "/scopes/" + p
					require.Equal(t, master, answer(off, ctx, method, path), "%s %s %s %s", name, tenant, method, p)
					got := answer(on, ctx, method, path)
					if name != "unauthenticated" && tenant != "one" && method == http.MethodPost {
						require.Equal(t, master.Code, got.Code, "%s %s %s", name, tenant, p)
						require.Equal(t, master.Body, got.Body, "%s %s %s", name, tenant, p)
					}
					if got != master {
						differs++
					}
				}
			}
		}
	}
	require.Positive(t, differs, "the harness tells a registered route apart")
}

// Scoped page tokens are signed with a key derived from the API key hash
// secret, bound to its purpose, and never from a placeholder or short value.
func TestHostingScopeTokenKey(t *testing.T) {
	for _, weak := range []string{"", "short", "change-me-change-me-change-me-change-me", "${EVS_API_KEY_HASH_SECRET}-padding-padding-padding"} {
		require.Nil(t, hostingScopeTokenKey(weak), weak)
	}
	secret := "s3cr3t-s3cr3t-s3cr3t-s3cr3t-s3cr3t-s3cr3t-"
	key := hostingScopeTokenKey(secret)
	require.Len(t, key, 32)
	require.Equal(t, key, hostingScopeTokenKey(secret), "every replica derives the same key")
	require.NotEqual(t, key, hostingScopeTokenKey(secret+"x"))
	preview, err := publicPreviewSigningKey(nil, secret)
	require.NoError(t, err)
	require.NotEqual(t, preview, key, "purpose-bound: not the preview key")
	require.NotContains(t, string(key), secret)
}
