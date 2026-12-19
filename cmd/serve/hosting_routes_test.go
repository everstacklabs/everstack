package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func placesTemplate(template string) bool {
	return strings.HasPrefix(template, "/v1/hosting/scopes/places")
}

func deploymentsTemplate(template string) bool {
	return template == "/v1/hosting/me/visit" || template == "/v1/hosting/scopes/overview" || template == "/v1/hosting/scopes/nav"
}

// Check the live registrations against the independent raw permission inventory.
// An omitted registrar, a shadowed route or the wrong wrapper must fail.
func TestHostingRouteBindings(t *testing.T) {
	router := mux.NewRouter()
	// Every feature gets its own instance so a route bound to the wrong set fails.
	all := projects.Instances{"one": {}, "two": {}, "three": {}, "four": {}}
	sets := hostingRouteInstances(all, projects.Instances{"two": {}}, projects.Instances{"three": {}})
	sets["buckets"] = projects.Instances{"one": {}}
	sets["sites"] = projects.Instances{"four": {}}
	sets["scopes"] = projects.Instances{"four": {}, "one": {}}
	sets["deployments"] = projects.Instances{"one": {}}
	sets["personal"] = projects.Instances{"one": {}, "three": {}}
	var got, want []string
	table := agents.NewHostingRoutes()
	bind := registerHostingRoutes(table, sets, func(template, method, permission string, h *http.Handler, instances projects.Instances) {
		require.Nil(t, *h)
		got = append(got, method+" "+template+" "+permission)
		router.HandleFunc(template, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Matched", template)
			w.Header().Set("Instances", strings.Join(instances.IDs(), ","))
			(*h).ServeHTTP(w, r)
		}).Methods(method)
	})
	wrapper := func(scope string) func(http.HandlerFunc) http.Handler {
		return func(next http.HandlerFunc) http.Handler {
			require.NotNil(t, next)
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Scope", scope)
			})
		}
	}
	bind(agents.CreateServer(), wrapper("tenant"), wrapper("sandbox"))
	for _, line := range strings.Split(otherSandboxRoutes, "\n") {
		fields := strings.Fields(line)
		template := fields[1]
		if !strings.HasPrefix(template, "/v1/hosting/") && !strings.HasPrefix(template, "/v1/sandbox/instances/{sandbox_id}/app") {
			continue
		}
		want = append(want, line)
		scope, instances := "tenant", "four,one,three,two"
		if strings.HasPrefix(template, "/v1/hosting/apps/") {
			scope, instances = "sandbox", "two"
		} else if strings.Contains(template, "/buckets") {
			instances = "one"
		} else if strings.HasSuffix(template, "/move") {
			instances = "four"
		} else if strings.HasSuffix(template, "/usage") {
			instances = "three"
		} else if deploymentsTemplate(template) {
			instances = "one"
		} else if placesTemplate(template) {
			instances = "one,three"
		} else if strings.HasPrefix(template, "/v1/hosting/scopes/") {
			instances = "four,one"
		} else if strings.HasPrefix(template, "/v1/sandbox/") {
			scope = "sandbox"
		}
		w := httptest.NewRecorder()
		path := machineParam.ReplaceAllString(template, "id")
		router.ServeHTTP(w, httptest.NewRequest(fields[0], path, nil))
		require.Equal(t, template, w.Header().Get("Matched"), line)
		require.Equal(t, scope, w.Header().Get("Scope"), line)
		require.Equal(t, instances, w.Header().Get("Instances"), line)
	}
	require.ElementsMatch(t, want, got)
	for _, route := range table.Freeze() {
		handler := (*agents.Server).HandleHostingProjects
		switch {
		case strings.HasPrefix(route.Template, "/v1/hosting/apps/"):
			handler = (*agents.Server).HandlePushDeploy
		case strings.Contains(route.Template, "/buckets"):
			handler = (*agents.Server).HandleHostingBuckets
		case route.Template == "/v1/hosting/prices":
			handler = (*agents.Server).HandleHostingPrices
		case strings.HasSuffix(route.Template, "/usage"):
			handler = (*agents.Server).HandleHostingUsage
		case deploymentsTemplate(route.Template):
			handler = (*agents.Server).HandleHostingDeployments
		case placesTemplate(route.Template):
			handler = (*agents.Server).HandleHostingPlaces
		case route.Template == "/v1/hosting/scopes/resolve":
			handler = (*agents.Server).HandleHostingScopes
		case strings.HasPrefix(route.Template, "/v1/hosting/scopes/"):
			handler = (*agents.Server).HandleHostingScopeReads
		case strings.HasPrefix(route.Template, "/v1/sandbox/"):
			handler = (*agents.Server).HandleSandboxApp
		}
		require.Equal(t, reflect.ValueOf(handler).Pointer(), reflect.ValueOf(route.Handle).Pointer(), route.Template)
	}

	for _, tc := range []struct{ method, path string }{
		{"GET", "/v1/hosting/projects/unplaced"},
		{"POST", "/v1/hosting/projects/p/environments/e/other"},
		{"POST", "/v1/hosting/projects/p/environments/e/placements/extra"},
		{"DELETE", "/v1/hosting/projects/p/environments/e/placements/c/other"},
		{"GET", "/v1/hosting/apps/id/push-deploy/extra"},
		{"PUT", "/v1/hosting/projects"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		require.Empty(t, w.Header().Get("Scope"), tc.path)
		require.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, w.Code)
	}
}

func TestHostingFeatureRegistration(t *testing.T) {
	table := agents.NewHostingRoutes()
	server := agents.CreateServer()
	route := agents.HostingRoute{
		Method: "POST", Template: "/v1/hosting/projects/{project_id}/environments/{environment_id}/other",
		Permission: "sandboxes.write", Auth: agents.AuthTenantVerified, Instances: "pilot", Owner: "example",
		Handle: func(s *agents.Server, w http.ResponseWriter, r *http.Request) {
			require.Same(t, server, s)
			require.Equal(t, "env", mux.Vars(r)["environment_id"])
			w.WriteHeader(http.StatusCreated)
		},
	}
	table.Add(route)
	require.Panics(t, func() { table.Add(route) })
	server.HostingCapabilities.Provide("example", []string{"pilot"}, func(_ context.Context, in capabilities.Input) (map[string]bool, error) {
		return map[string]bool{"pilot": in.Tenant == "one"}, nil
	})
	router := mux.NewRouter()
	// Usage and sites are listed for one, buckets for two, so each feature's
	// capability keys must appear only for its own instance.
	sets := map[string]projects.Instances{"projects": {"one": {}, "two": {}}, "push": nil,
		"usage": {"one": {}}, "buckets": {"two": {}}, "sites": {"one": {}}, "scopes": nil, "deployments": nil, "personal": nil, "pilot": {"one": {}}}
	server.SetSandboxManager(&sandbox.SandboxManager{})
	server.SetSandboxApps(&apps.Service{Projects: &projects.Store{Instances: sets["projects"]}})
	bind := registerHostingRoutes(table, sets, func(template, method, permission string, h *http.Handler, instances projects.Instances) {
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*h).ServeHTTP(w, r) })
		router.Handle(template, withRawInstancePermission(nil, template, permission, next, instances)).Methods(method)
	})
	bind(server, func(h http.HandlerFunc) http.Handler { return server.RequireVerifiedTenant(h) },
		func(h http.HandlerFunc) http.Handler { return server.RequireSandboxOwnership(h) })
	route.Method = "PATCH"
	require.Panics(t, func() { table.Add(route) })
	require.Panics(t, func() { server.HostingCapabilities.Requires("pilot", "enabled") })
	w := httptest.NewRecorder()
	viewer := hostingCallers[3].context(t.Context(), "one")
	router.ServeHTTP(w, httptest.NewRequestWithContext(viewer, "POST", "/v1/hosting/projects/p/environments/env/other", nil))
	require.Equal(t, http.StatusForbidden, w.Code)
	for tenant, want := range map[string]int{"one": 201, "two": 404, "unlisted": 404} {
		w := httptest.NewRecorder()
		ctx := hostingCallers[0].context(t.Context(), tenant)
		router.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/v1/hosting/projects/p/environments/env/other", nil))
		require.Equal(t, want, w.Code, tenant)

		w = httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/v1/hosting/capabilities", nil))
		require.Equal(t, 200, w.Code)
		var response map[string]bool
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		value, present := response["pilot"]
		require.Equal(t, tenant != "unlisted", present)
		require.Equal(t, tenant == "one", value)
		for key, owner := range map[string]string{"usage": "one", "product_placements": "one", "buckets": "two", "can_write_buckets": "two"} {
			_, present := response[key]
			require.Equal(t, tenant == owner, present, "%s for %s", key, tenant)
		}
	}
}

func TestHostingRouteGuards(t *testing.T) {
	var table agents.HostingRoutes
	r := agents.HostingRoute{Method: "GET", Template: "/v1/hosting/apps/{sandbox_id}/test", Permission: "sandboxes.read",
		Auth: agents.AuthTenantVerified, Instances: "missing", Owner: "example", Handle: (*agents.Server).HandleSandboxApp}
	require.Panics(t, func() { table.Add(r) })
	r.Auth = agents.AuthSandboxOwned
	table.Add(r)
	require.PanicsWithValue(t, "unknown Hosting instance set: missing", func() { registerHostingRoutes(&table, nil, nil) })
	require.PanicsWithValue(t, "Hosting instance set exceeds projects: pilot", func() {
		registerHostingRoutes(&table, map[string]projects.Instances{"pilot": {"other": {}}}, nil)
	})
}

func TestHostingProjectsRejectsUnknownEnvironmentPost(t *testing.T) {
	// Even if a registrar accidentally points a new operation at the original
	// handler, the presence of environment_id must never select Place.
	server := agents.CreateServer()
	server.SetSandboxApps(&apps.Service{Projects: &projects.Store{Instances: projects.Instances{"one": {}}}})
	router := mux.NewRouter()
	router.HandleFunc("/v1/hosting/projects/{project_id}/environments/{environment_id}/other", server.HandleHostingProjects).Methods("POST")
	ctx := hostingCallers[0].context(t.Context(), "one")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "POST", "/v1/hosting/projects/p/environments/env/other", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestHostingBuildSettingsDependencies(t *testing.T) {
	var r capabilities.Registry
	keys := []string{"docker_images", "plans", "private_network", "address", "previews"}
	r.Provide("test", keys, func(context.Context, capabilities.Input) (map[string]bool, error) {
		return map[string]bool{"docker_images": true, "plans": true, "private_network": true, "address": true, "previews": true}, nil
	})
	registerHostingCapabilities(&r)
	got := r.Compute(t.Context(), capabilities.Input{Tenant: "one", Enabled: true, Access: projects.Permissions{Read: true}})
	require.NotContains(t, got, "build_settings")
	for _, key := range keys {
		require.Contains(t, got, key)
		require.False(t, got[key])
	}
}
