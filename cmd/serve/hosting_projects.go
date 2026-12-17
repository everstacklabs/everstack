package serve

import (
	"net/http"
	"os"
	"strings"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/ui"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
)

func hostingInstancesFromEnv() (projects.Instances, error) {
	if enabled, _ := envBoolValue("EVS_HOSTING_PROJECTS_ENABLED"); !enabled {
		return nil, nil
	}
	return projects.ParseInstances(os.Getenv("EVS_HOSTING_PROJECTS_INSTANCES"))
}

// Upgrade every controller before enabling this switch in a later deploy.
func pushInstancesFromEnv(instances projects.Instances) projects.Instances {
	if enabled, _ := envBoolValue("EVS_HOSTING_PUSH_DEPLOYS_ENABLED"); !enabled {
		return nil
	}
	if canary := strings.TrimSpace(os.Getenv("EVS_SANDBOX_APPS_CANARY_TENANT")); canary != "" {
		if !instances.Contains(canary) {
			return nil
		}
		return projects.Instances{canary: {}}
	}
	return instances
}

// Classify registered templates, never a caller-supplied URL or tenant header.
func hostingOnlyRoute(template string) bool {
	switch template {
	case "/v1/sandbox/app-services/{service_id}/probe",
		"/v1/sandbox/app-services/{service_id}/inspect",
		"/v1/sandbox/app-services/{service_id}/connect",
		"/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/preview",
		"/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/icon":
		return true
	}
	return strings.HasPrefix(template, "/v1/hosting/")
}

// "buckets", "sites" and "scopes" start empty: startup fills them from
// their own switches, so an instance not listed there sees exactly master.
func hostingRouteInstances(allowed, push, usage projects.Instances) map[string]projects.Instances {
	return map[string]projects.Instances{
		"projects": allowed,
		"push":     push,
		"usage":    usage,
		"buckets":  nil,
		"sites":    nil,
		"scopes":   nil,
	}
}

// Wire providers here before serving. Only registered keys are emitted.
// Providers still check their own rollout, readiness and caller permissions.
func registerHostingCapabilities(r *capabilities.Registry) {
	for _, feature := range []string{"docker_images", "plans", "private_network", "address", "previews"} {
		r.Requires(feature, "build_settings")
	}
	r.Freeze()
}

// The raw mux must claim these exact paths before the /v1 prefix is mounted.
// Bind only after the agents server and its authentication wrappers exist.
func registerHostingRoutes(
	table *agents.HostingRoutes,
	sets map[string]projects.Instances,
	register func(string, string, string, *http.Handler, projects.Instances),
) func(*agents.Server, func(http.HandlerFunc) http.Handler, func(http.HandlerFunc) http.Handler) {
	// A feature can narrow the main allowlist but cannot expand it.
	for name, set := range sets {
		for tenant := range set {
			if !sets["projects"].Contains(tenant) {
				panic("Hosting instance set exceeds projects: " + name)
			}
		}
	}
	routes := table.Freeze()
	handlers := make([]http.Handler, len(routes))
	for i, route := range routes {
		instances, ok := sets[route.Instances]
		if !ok {
			panic("unknown Hosting instance set: " + route.Instances)
		}
		// Scoped reads are new paths: with the switch off they are not
		// registered at all, so every method and every caller, signed in or
		// not, gets exactly the router's answer for an unknown path, as on
		// master.
		if route.Instances == "scopes" && len(instances) == 0 {
			continue
		}
		register(route.Template, route.Method, route.Permission, &handlers[i], instances)
	}
	return func(server *agents.Server, rawTenantVerified, rawSandboxOwned func(http.HandlerFunc) http.Handler) {
		server.HostingCapabilities.Provide("prices", []string{"show_prices"}, server.HostingPriceCapabilities)
		provideHostingUsageCapability(&server.HostingCapabilities, server, sets["usage"])
		server.RegisterHostingProductCapabilitiesFor(sets["sites"])
		server.RegisterHostingBucketCapabilitiesFor(sets["buckets"])
		registerHostingCapabilities(&server.HostingCapabilities)
		for i, route := range routes {
			wrap := rawTenantVerified
			if route.Auth == agents.AuthSandboxOwned {
				wrap = rawSandboxOwned
			}
			handlers[i] = wrap(func(w http.ResponseWriter, r *http.Request) {
				route.Handle(server, w, r)
			})
		}
	}
}

func registerDatabaseRoutes(register func(string, string, string, *http.Handler), services *http.Handler) {
	register("/v1/sandbox/app-services", "GET", "sandboxes.read", services)
	register("/v1/sandbox/app-services", "POST", "sandboxes.write", services)
	register("/v1/sandbox/app-services/{service_id}", "DELETE", "sandboxes.delete", services)
	register("/v1/sandbox/app-services/{service_id}/restore", "POST", "sandboxes.write", services)
	register("/v1/sandbox/app-services/{service_id}/probe", "POST", "sandboxes.write", services)
	register("/v1/sandbox/app-services/{service_id}/inspect", "POST", "sandboxes.write", services)
	register("/v1/sandbox/app-services/{service_id}/connect", "GET", "sandboxes.write", services)
}

func registerSnapshotRoutes(register func(string, string, string, *http.Handler), list, create, get, remove *http.Handler) {
	register("/v1/snapshots", "GET", "sandboxes.view", list)
	register("/v1/snapshots", "POST", "sandboxes.write", create)
	register("/v1/snapshots/{snapshot_id}", "GET", "sandboxes.read", get)
	register("/v1/snapshots/{snapshot_id}", "DELETE", "sandboxes.delete", remove)
}

// hostingRouteRegistrar is the gateway's registrar for Hosting routes: the
// raw instance permission check, then the bound handler, or notReady until
// the sandbox runtime has bound it.
func hostingRouteRegistrar(router *mux.Router, policy *sqlx.DB, notReady http.Handler) func(string, string, string, *http.Handler, projects.Instances) {
	return func(pattern, method, permission string, h *http.Handler, instances projects.Instances) {
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if handler := *h; handler != nil {
				handler.ServeHTTP(w, r)
			} else {
				notReady.ServeHTTP(w, r)
			}
		})
		router.Handle(pattern, withRawInstancePermission(policy, pattern, permission, next, instances)).Methods(method)
	}
}

// rawHostingAuth returns the gateway's verified-tenant and sandbox-owner
// wrappers for raw Hosting routes, with CLI device token authentication.
func rawHostingAuth(server *agents.Server, tokens *deviceauth.TokenManager, authDB, policy *sqlx.DB) (tenantVerified, sandboxOwned func(http.HandlerFunc) http.Handler) {
	tenantVerified = func(h http.HandlerFunc) http.Handler {
		return withRawDeviceTokenAuth(server.RequireVerifiedTenant(h), tokens, authDB, policy)
	}
	sandboxOwned = func(h http.HandlerFunc) http.Handler {
		return withRawDeviceTokenAuth(server.RequireSandboxOwnership(h), tokens, authDB, policy)
	}
	return tenantVerified, sandboxOwned
}

// mountSPAFallback mounts the UI catch-all. It must be the router's last
// route, so it also answers every path nothing else registered.
func mountSPAFallback(router *mux.Router) {
	spaHandler := ui.NewSPAHandler()
	router.PathPrefix("/").MatcherFunc(func(r *http.Request, rm *mux.RouteMatch) bool {
		// Don't match paths handled by explicit routes (OAuth, webhooks, etc.)
		p := r.URL.Path
		if strings.HasPrefix(p, "/mcp/oauth/") {
			return false
		}
		if strings.HasPrefix(p, "/api/auth/") {
			return false
		}
		if strings.HasPrefix(p, "/oauth/") || p == "/.well-known/oauth-authorization-server" {
			return false
		}
		return true
	}).Handler(spaHandler)
}
