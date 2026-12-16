package serve

import (
	"net/http"
	"os"
	"strings"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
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

func registerHostingRoutes(register func(string, string, string, *http.Handler), projects, app, push *http.Handler) {
	register("/v1/hosting/apps/{sandbox_id}/push-deploy", "GET", "sandboxes.read", push)
	register("/v1/hosting/apps/{sandbox_id}/push-deploy", "PUT", "sandboxes.write", push)
	register("/v1/hosting/capabilities", "GET", "sandboxes.read", projects)
	register("/v1/hosting/projects", "GET", "sandboxes.read", projects)
	register("/v1/hosting/projects", "POST", "sandboxes.write", projects)
	register("/v1/hosting/projects/{project_id}", "PATCH", "sandboxes.write", projects)
	register("/v1/hosting/projects/{project_id}", "DELETE", "sandboxes.delete", projects)
	register("/v1/hosting/projects/{project_slug}/environments/{environment_slug}", "GET", "sandboxes.read", projects)
	register("/v1/hosting/projects/{project_id}/environments/{environment_id}/placements", "POST", "sandboxes.write", projects)
	register("/v1/hosting/projects/{project_id}/environments/{environment_id}/placements/{component_id}", "DELETE", "sandboxes.write", projects)
	register("/v1/hosting/unplaced", "GET", "sandboxes.read", projects)
	register("/v1/sandbox/instances/{sandbox_id}/app", "POST", "sandboxes.write", app)
	register("/v1/sandbox/instances/{sandbox_id}/app", "GET", "sandboxes.read", app)
	register("/v1/sandbox/instances/{sandbox_id}/app/variables", "GET", "sandboxes.read", app)
	register("/v1/sandbox/instances/{sandbox_id}/app/variables/detach", "POST", "sandboxes.write", app)
	register("/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}", "GET", "sandboxes.read", app)
	register("/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/logs", "GET", "sandboxes.read", app)
	register("/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/preview", "GET", "sandboxes.read", app)
	register("/v1/sandbox/instances/{sandbox_id}/app/releases/{release_id}/icon", "GET", "sandboxes.read", app)
	register("/v1/sandbox/instances/{sandbox_id}/app", "DELETE", "sandboxes.delete", app)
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
