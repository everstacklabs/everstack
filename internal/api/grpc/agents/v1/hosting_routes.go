package v1

import (
	"net/http"
	"slices"
	"strings"
)

type RouteAuth int

const (
	AuthTenantVerified RouteAuth = iota + 1
	AuthSandboxOwned
)

type HostingRoute struct {
	Method, Template, Permission string
	Auth                         RouteAuth
	Instances                    string
	Owner                        string
	Handle                       func(*Server, http.ResponseWriter, *http.Request)
}

// HostingRoutes is built once per gateway before the raw mux is mounted.
type HostingRoutes struct {
	rows   []HostingRoute
	frozen bool
}

func (t *HostingRoutes) Add(r HostingRoute) {
	if t.frozen {
		panic("late Hosting route: " + r.Template)
	}
	if r.Method == "" || r.Template == "" || r.Permission == "" || r.Owner == "" || r.Instances == "" || r.Handle == nil {
		panic("incomplete Hosting route: " + r.Template)
	}
	if (r.Auth != AuthTenantVerified && r.Auth != AuthSandboxOwned) ||
		(r.Auth == AuthSandboxOwned) != strings.Contains(r.Template, "{sandbox_id}") {
		panic("invalid Hosting route auth: " + r.Template)
	}
	for _, registered := range t.rows {
		if registered.Method == r.Method && registered.Template == r.Template {
			panic("duplicate Hosting route: " + r.Method + " " + r.Template)
		}
	}
	t.rows = append(t.rows, r)
}

func (t *HostingRoutes) Freeze() []HostingRoute {
	t.frozen = true
	return slices.Clone(t.rows)
}

// Each feature adds one registrar here. Use Add for each exact mux template,
// including separate handlers for new operations under an environment.
func NewHostingRoutes() *HostingRoutes {
	t := &HostingRoutes{}
	registerHostingPush(t)
	registerHostingProjects(t)
	RegisterHostingProductRoutes(t)
	RegisterHostingBucketRoutes(t)
	registerHostingPrices(t)
	registerHostingUsage(t)
	registerHostingScopes(t)
	registerHostingDeployments(t)
	registerHostingPlaces(t)
	registerSandboxApps(t)
	return t
}

// The original handlers each serve a family with the same ownership and rollout.
func (t *HostingRoutes) group(r HostingRoute) func(method, template, permission string) {
	return func(method, template, permission string) {
		r.Method, r.Template, r.Permission = method, template, permission
		t.Add(r)
	}
}

func registerHostingPush(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "push", Instances: "push", Auth: AuthSandboxOwned, Handle: (*Server).HandlePushDeploy})
	add("GET", "/v1/hosting/apps/{sandbox_id}/push-deploy", "sandboxes.read")
	add("PUT", "/v1/hosting/apps/{sandbox_id}/push-deploy", "sandboxes.write")
}

const (
	capabilitiesPath = "/v1/hosting/capabilities"
	projectsPath     = "/v1/hosting/projects"
	projectPath      = "/v1/hosting/projects/{project_id}"
	environmentPath  = "/v1/hosting/projects/{project_slug}/environments/{environment_slug}"
	placementsPath   = "/v1/hosting/projects/{project_id}/environments/{environment_id}/placements"
	placementPath    = placementsPath + "/{component_id}"
	unplacedPath     = "/v1/hosting/unplaced"
)

func registerHostingProjects(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "projects", Instances: "projects", Auth: AuthTenantVerified, Handle: (*Server).HandleHostingProjects})
	add("GET", capabilitiesPath, "sandboxes.read")
	add("GET", projectsPath, "sandboxes.read")
	add("POST", projectsPath, "sandboxes.write")
	add("PATCH", projectPath, "sandboxes.write")
	add("DELETE", projectPath, "sandboxes.delete")
	add("GET", environmentPath, "sandboxes.read")
	add("POST", placementsPath, "sandboxes.write")
	add("DELETE", placementPath, "sandboxes.write")
	add("GET", unplacedPath, "sandboxes.read")
}

func registerSandboxApps(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "apps", Instances: "projects", Auth: AuthSandboxOwned, Handle: (*Server).HandleSandboxApp})
	add("POST", "/v1/sandbox/instances/{sandbox_id}/app", "sandboxes.write")
	add("GET", "/v1/sandbox/instances/{sandbox_id}/app", "sandboxes.read")
	add("GET", "/v1/sandbox/instances/{sandbox_id}/app/variables", "sandboxes.read")
	add("POST", "/v1/sandbox/instances/{sandbox_id}/app/variables/detach", "sandboxes.write")
	add("GET", "/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}", "sandboxes.read")
	add("GET", "/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/logs", "sandboxes.read")
	add("GET", "/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/preview", "sandboxes.read")
	add("GET", "/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/icon", "sandboxes.read")
	add("DELETE", "/v1/sandbox/instances/{sandbox_id}/app", "sandboxes.delete")
}
