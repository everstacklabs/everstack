package serve

import (
	"net/http"
	"os"
	"strings"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/ui"
	"github.com/gorilla/mux"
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

// "buckets", "sites", "scopes", "deployments", "deployments_pages" and
// "personal" start empty: startup fills them from their own switches, so an
// instance not listed there sees exactly master. "deployments_pages" gates no
// route; it only decides where the pages capability is emitted.
func hostingRouteInstances(allowed, push, usage projects.Instances) map[string]projects.Instances {
	return map[string]projects.Instances{
		"projects":          allowed,
		"push":              push,
		"usage":             usage,
		"buckets":           nil,
		"sites":             nil,
		"scopes":            nil,
		"deployments":       nil,
		"deployments_pages": nil,
		"personal":          nil,
	}
}

// newHostingSet names the instance sets of routes master never had.
func newHostingSet(name string) bool {
	return name == "scopes" || name == "deployments" || name == "personal"
}

// Wire providers here before serving. Only registered keys are emitted.
// Providers still check their own rollout, readiness and caller permissions.
func registerHostingCapabilities(r *capabilities.Registry) {
	for _, feature := range []string{"docker_images", "plans", "private_network", "address", "previews"} {
		r.Requires(feature, "build_settings")
	}
	// The project and thing pages and server Pinned and Recent each hang off
	// the Deployments nav, and neither needs the other.
	r.Requires("deployments_pages", "deployments_nav")
	r.Requires("deployments_personal", "deployments_nav")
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
		if newHostingSet(route.Instances) != newHostingPath(route.Template) {
			panic("Hosting route behind the scopes switch is not a new path: " + route.Template)
		}
		if newHostingSet(route.Instances) && len(instances) == 0 {
			continue
		}
		register(route.Template, route.Method, route.Permission, &handlers[i], instances)
	}
	return func(server *agents.Server, rawTenantVerified, rawSandboxOwned func(http.HandlerFunc) http.Handler) {
		server.HostingCapabilities.Provide("prices", []string{"show_prices"}, server.HostingPriceCapabilities)
		provideHostingUsageCapability(&server.HostingCapabilities, server, sets["usage"])
		server.RegisterHostingProductCapabilitiesFor(sets["sites"])
		server.RegisterHostingBucketCapabilitiesFor(sets["buckets"])
		server.RegisterHostingDeploymentsCapabilityFor(sets["deployments"])
		server.RegisterHostingDeploymentsPagesCapabilityFor(sets["deployments_pages"])
		server.RegisterHostingPlacesCapabilityFor(sets["personal"])
		server.RegisterHostingScopeCapabilitiesFor(sets["scopes"])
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
