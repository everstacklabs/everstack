package serve

import "net/http"

func registerHostingRoutes(register func(string, string, string, *http.Handler), projects, app *http.Handler) {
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
	register("/v1/sandbox/instances/{sandbox_id}/app", "DELETE", "sandboxes.delete", app)
}
