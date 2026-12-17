package v1

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/httpcors"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/gorilla/mux"
)

var hostingOrigins = httpcors.PolicyFromEnv()

func (s *Server) HandleHostingProjects(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	timeout := 5 * time.Second
	if r.Method != http.MethodGet {
		// Leave time for PostgreSQL's five-second lock timeout to reach the caller as ErrBusy.
		timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	var store *projects.Store
	if host := s.sandboxApps; host != nil && (host.CanaryTenant == "" || host.CanaryTenant == tenant) {
		store = host.Projects.For(tenant)
	}
	// Use the matched template, never a suffix or a set of path variables.
	// A new POST under an environment must never be treated as a placement.
	route := mux.CurrentRoute(r)
	if route == nil {
		http.NotFound(w, r)
		return
	}
	template, err := route.GetPathTemplate()
	describe := r.Method == http.MethodGet && template == capabilitiesPath
	if err != nil || (store == nil && !describe) {
		http.NotFound(w, r)
		return
	}
	if status, msg := hostingOrigins.CookieWriteRejection(r, httpcors.WriteGuardOptions{RequireJSON: true}); status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	if len(r.URL.Path) > 2048 || len(r.URL.RawQuery) > 1024 || (r.Method == http.MethodGet && r.ContentLength != 0) {
		writeHostingError(w, projects.ErrInvalid)
		return
	}
	access := projects.Access(ctx, tenant)
	vars := mux.Vars(r)
	if describe {
		if r.URL.RawQuery != "" {
			writeHostingError(w, projects.ErrInvalid)
			return
		}
		if !contextkeys.IsDashboardUser(ctx) {
			writeJSONError(w, 403, "hosting access denied")
			return
		}
		// Keep the original disabled response identical for callers who cannot
		// read this instance, even when it has registered feature providers.
		ctx = bucketCredentialContext(ctx, r, tenant)
		writeHostingJSON(w, s.HostingCapabilities.Compute(ctx, capabilities.Input{Tenant: tenant, Access: access, Enabled: store != nil && access.Read}))
		return
	}
	var allowed bool
	switch r.Method + " " + template {
	case "GET " + projectsPath, "GET " + unplacedPath, "GET " + environmentPath:
		allowed = access.Read
	case "POST " + projectsPath, "PATCH " + projectPath:
		allowed = access.Write
	case "POST " + placementsPath, "DELETE " + placementPath, "POST " + placementMovePath:
		allowed = access.Production
	case "DELETE " + projectPath:
		allowed = access.Delete
	default:
		http.NotFound(w, r)
		return
	}
	if !allowed {
		writeJSONError(w, 403, "hosting access denied")
		return
	}

	var result any
	if r.Method == http.MethodGet {
		result, err = s.readHosting(ctx, store, r, tenant, template, vars)
	} else {
		result, err = changeHosting(ctx, store, w, r, tenant, template, vars)
	}
	if err != nil {
		writeHostingError(w, err)
		return
	}
	if result == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeHostingJSON(w, result)
}

func (s *Server) readHosting(ctx context.Context, store *projects.Store, r *http.Request, tenant, template string, vars map[string]string) (any, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["after"]) > 1 {
		return nil, projects.ErrInvalid
	}
	if q.Has("include") {
		return s.readHostingProducts(bucketCredentialContext(ctx, r, tenant), tenant, template, vars, q)
	}
	if template == environmentPath {
		if r.URL.RawQuery != "" {
			return nil, projects.ErrInvalid
		}
		return store.Environment(ctx, tenant, vars["project_slug"], vars["environment_slug"])
	}
	after := q.Get("after")
	q.Del("after")
	if template == projectsPath && len(q) == 1 && len(q["view"]) == 1 && q.Get("view") == "services" {
		return store.Directory(ctx, tenant, after)
	}
	if len(q) != 0 {
		return nil, projects.ErrInvalid
	}
	if template == unplacedPath {
		return store.Unplaced(ctx, tenant, after)
	}
	return store.List(ctx, tenant, after)
}

func changeHosting(ctx context.Context, store *projects.Store, w http.ResponseWriter, r *http.Request, tenant, template string, vars map[string]string) (any, error) {
	if r.URL.RawQuery != "" {
		return nil, projects.ErrInvalid
	}
	if result, handled, err := changeProduct(ctx, store, w, r, tenant, template, vars); handled {
		return result, err
	}
	decode := func(body any) bool {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		return dec.Decode(body) == nil && dec.Decode(new(any)) == io.EOF
	}
	project, env, component := vars["project_id"], vars["environment_id"], vars["component_id"]
	switch r.Method {
	case http.MethodPost:
		if template == placementsPath {
			var in projects.Placement
			if !decode(&in) {
				return nil, projects.ErrInvalid
			}
			return store.Place(ctx, tenant, project, env, in)
		}
		var in struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
		}
		if !decode(&in) {
			return nil, projects.ErrInvalid
		}
		return store.Create(ctx, tenant, contextkeys.GetAuthenticatedUserID(ctx), in.Slug, in.Name)
	case http.MethodPatch:
		var in struct {
			Slug     string `json:"slug"`
			Name     string `json:"name"`
			Revision int64  `json:"revision"`
		}
		if !decode(&in) {
			return nil, projects.ErrInvalid
		}
		return store.Rename(ctx, tenant, project, in.Revision, in.Slug, in.Name)
	case http.MethodDelete:
		var in projects.Removal
		if !decode(&in) {
			return nil, projects.ErrInvalid
		}
		if template == placementPath {
			return store.Remove(ctx, tenant, project, env, component, in)
		}
		return nil, store.Delete(ctx, tenant, project, in)
	}
	return nil, projects.ErrInvalid
}

func writeHostingJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func writeHostingError(w http.ResponseWriter, err error) {
	var conflict *projects.Conflict
	if errors.As(err, &conflict) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		writeHostingJSON(w, map[string]string{"code": conflict.Code, "error": conflict.Message})
		return
	}
	var review *projects.AutomationConflict
	if errors.As(err, &review) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		writeHostingJSON(w, map[string]any{"code": "automation_confirmation_required", "error": review.Error(), "automations": review.Automations, "fingerprint": review.Fingerprint})
		return
	}
	for _, e := range []struct {
		status int
		public error
	}{
		{503, sandbox.ErrProductionUnavailable},
		{400, projects.ErrInvalid}, {403, errStreamSession}, {403, projects.ErrForbidden}, {404, projects.ErrNotFound},
		{409, projects.ErrControlPort}, {409, projects.ErrVolume}, {409, projects.ErrChanged}, {409, projects.ErrConflict}, {409, projects.ErrBusy}, {409, projects.ErrTailnet}, {409, projects.ErrLimit}, {409, projects.ErrAutomationLimit},
	} {
		if errors.Is(err, e.public) {
			writeJSONError(w, e.status, e.public.Error())
			return
		}
	}
	writeJSONError(w, http.StatusServiceUnavailable, "hosting unavailable")
}
