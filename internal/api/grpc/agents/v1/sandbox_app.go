package v1

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gorilla/mux"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/httpcors"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/gitplan"
)

func (s *Server) SetSandboxApps(service *apps.Service) {
	s.sandboxApps = service
	if service != nil && service.Projects != nil {
		service.Projects.LiveControlPort = s.sandboxMgr.LiveControlPort
	}
}

// HandleSandboxApp is registered behind rawSandboxOwned, just like the process
// session API. Never accept a tenant, sandbox ID or forwarding target in JSON.
func (s *Server) HandleSandboxApp(w http.ResponseWriter, r *http.Request) {
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	inst, ok := ResolvedSandboxFromContext(r.Context())
	if !ok || inst == nil || !(sandbox.TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
		writeJSONError(w, http.StatusNotFound, "sandbox not found")
		return
	}
	service := s.sandboxApps
	if service != nil && service.CanaryTenant != "" && service.CanaryTenant != tenant {
		service = nil
	}
	rollout := service != nil && service.Projects.EnabledFor(tenant)
	release := mux.Vars(r)["release_id"]
	if release != "" && r.Method == http.MethodGet && (strings.HasSuffix(r.URL.Path, "/preview") || strings.HasSuffix(r.URL.Path, "/icon")) {
		var image []byte
		if rollout && service.Previews != nil && s.sandboxMgr.TenantActive(r.Context(), tenant) {
			image = service.PreviewImage(r.Context(), tenant, inst.ID, release, strings.HasSuffix(r.URL.Path, "/icon"))
		}
		if len(image) == 0 {
			writeJSONError(w, http.StatusNotFound, "sandbox not found")
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		_, _ = w.Write(image)
		return
	}
	// A capability lookup must never trigger a health request against a guest.
	w.Header().Set("Cache-Control", "no-store")
	if release == "" && r.Method == http.MethodGet && r.URL.Query().Get("capabilities") == "1" {
		w.Header().Set("Content-Type", "application/json")
		capabilities := map[string]bool{
			"enabled":             service != nil,
			"variables":           service.CanManageVariables(r.Context(), tenant) && sandbox.SupportsGuestGitCheckout(inst.Backend),
			"app_services":        service.CanManageVariables(r.Context(), tenant) && sandbox.SupportsGuestGitCheckout(inst.Backend) && service.Databases.Can(r.Context(), tenant, appservices.Use),
			"managed_releases":    service != nil && inst.Backend != "docker",
			"private_repo_deploy": service != nil && inst.Backend != "docker" && gitplan.Allowed(r.Context()),
		}
		if rollout {
			capabilities["workers"] = service.AcceptsWorkers(tenant) && sandbox.SupportsGuestGitCheckout(inst.Backend)
			if service.PushEnabled(tenant) && sandbox.SupportsGuestGitCheckout(inst.Backend) {
				capabilities["push_deploys"] = true
			}
		}
		_ = json.NewEncoder(w).Encode(capabilities)
		return
	}
	if service == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "sandbox app hosting is not enabled")
		return
	}
	if rollout && r.Method != http.MethodGet {
		if status, _ := hostingOrigins.CookieWriteRejection(r, httpcors.WriteGuardOptions{RequireJSON: r.Method == http.MethodPost}); status != 0 {
			r = r.WithContext(projects.DenyProductionWrite(r.Context()))
		}
	}
	if release != "" {
		s.handleSandboxRelease(w, r, service, tenant, inst.ID, release)
		return
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/variables/detach") {
		var patch apps.VariablePatch
		if !decodeServiceRequest(w, r, &patch) {
			return
		}
		if err := service.DetachServices(r.Context(), tenant, inst.ID, patch); err != nil {
			if errors.Is(err, projects.ErrForbidden) {
				writeHostingError(w, err)
				return
			}
			writeAppServiceError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/variables") {
		if !sandbox.SupportsGuestGitCheckout(inst.Backend) {
			writeJSONError(w, http.StatusConflict, apps.ErrManagedBackend.Error())
			return
		}
		result, err := service.Variables(r.Context(), tenant, inst.ID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeJSONError(w, http.StatusNotFound, "sandbox not found")
		case err != nil:
			writeJSONError(w, http.StatusServiceUnavailable, apps.ErrVariablesUnavailable.Error())
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(result)
		}
		return
	}
	var d apps.Deployment
	var err error
	switch r.Method {
	case http.MethodGet:
		page := apps.HistoryPage{Cursor: r.URL.Query().Get("cursor")}
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, parseErr := strconv.Atoi(raw)
			if parseErr != nil || n < 1 || n > 100 {
				writeJSONError(w, http.StatusBadRequest, apps.ErrHistoryPage.Error())
				return
			}
			page.Limit = n
		}
		d, err = service.StatusPage(r.Context(), tenant, inst.ID, page)
		if err == nil && d.Published && s.sandboxMgr.TenantActive(r.Context(), tenant) {
			service.CheckHealth(r.Context(), inst.ID, &d)
			d.Preview = service.PreviewStatus(r.Context(), tenant, inst.ID, d)
		}
	case http.MethodDelete:
		err = service.Unpublish(r.Context(), tenant, inst.ID)
	case http.MethodPost:
		// For a worker the caller must explicitly choose public=false, even
		// for a rollback or redeploy. A missing field or null is ambiguous.
		var input struct {
			apps.Request
			Worker      json.RawMessage `json:"worker"`
			Public      *bool           `json:"public"`
			KeepRunning *bool           `json:"keep_running"`
		}
		// Up to 64 KiB of variables plus JSON escape sequences and settings.
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 448<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF ||
			(input.Worker != nil && (!rollout || json.Unmarshal(input.Worker, &input.Request.Worker) != nil)) {
			writeJSONError(w, 400, "invalid app deployment")
			return
		}
		if input.Request.Worker && (input.Public == nil || (input.KeepRunning != nil && !*input.KeepRunning)) {
			writeJSONError(w, 400, apps.ErrWorker.Error())
			return
		}
		req := input.Request
		req.Public = input.Public != nil && *input.Public
		req.KeepRunning = input.KeepRunning != nil && *input.KeepRunning
		if req.Domain != nil && (req.Source != nil || req.Worker || req.Public || req.Rollback != "" || req.Redeploy != "" || req.Variables != nil) {
			writeJSONError(w, 400, "send domain changes separately")
			return
		}
		if inst.Config.NetworkMode == sandbox.NetworkDeny {
			writeJSONError(w, 403, "network policy does not allow hosting")
			return
		}
		if err := s.sandboxMgr.RequireSandboxBilling(tenant); err != nil {
			writeJSONError(w, 403, err.Error())
			return
		}
		req.CreatedBy = s.resolveUserID(r.Context())
		d, err = service.Deploy(r.Context(), tenant, inst.ID, req)
	default:
		writeJSONError(w, 405, "method not allowed")
		return
	}
	var conflict *projects.Conflict
	switch {
	case errors.As(err, &conflict), errors.Is(err, projects.ErrControlPort), errors.Is(err, projects.ErrVolume), errors.Is(err, projects.ErrForbidden), errors.Is(err, projects.ErrBusy), errors.Is(err, projects.ErrInvalid):
		writeHostingError(w, err)
	case errors.Is(err, apps.ErrScaleOverridden):
		writeHostingError(w, &projects.Conflict{Code: "scale_overridden", Message: "The minimum number of instances is managed by a scale override."})
	case errors.Is(err, apps.ErrLinkCapacity):
		writeJSONError(w, http.StatusTooManyRequests, apps.ErrLinkCapacity.Error())
	case errors.Is(err, appservices.ErrForbidden), errors.Is(err, appservices.ErrReference):
		writeAppServiceError(w, err)
	case errors.Is(err, apps.ErrVariables):
		writeJSONError(w, http.StatusBadRequest, apps.ErrVariables.Error())
	case errors.Is(err, apps.ErrVariablesUnavailable):
		writeJSONError(w, http.StatusServiceUnavailable, apps.ErrVariablesUnavailable.Error())
	case errors.Is(err, apps.ErrVariablesChanged):
		writeJSONError(w, http.StatusConflict, apps.ErrVariablesChanged.Error())
	case errors.Is(err, apps.ErrInvalid), errors.Is(err, apps.ErrWorker), errors.Is(err, apps.ErrSpec), errors.Is(err, apps.ErrDomain), errors.Is(err, apps.ErrDNS), errors.Is(err, apps.ErrHistoryPage):
		writeJSONError(w, 400, err.Error())
	case errors.Is(err, sandbox.ErrPrivateRepoPlan), errors.Is(err, github.ErrRepositoryAccess):
		writeJSONError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, apps.ErrManagedBackend), errors.Is(err, apps.ErrWorkerRunner), errors.Is(err, apps.ErrMode), errors.Is(err, apps.ErrBusy), errors.Is(err, apps.ErrUnavailable), errors.Is(err, apps.ErrChanged):
		writeJSONError(w, 409, err.Error())
	case errors.Is(err, apps.ErrUnhealthy):
		writeJSONError(w, 422, err.Error())
	case err != nil:
		writeJSONError(w, 503, "app hosting unavailable")
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(d)
	}
}

func (s *Server) handleSandboxRelease(w http.ResponseWriter, r *http.Request, service *apps.Service, tenant, id, release string) {
	var result any
	var err error
	if strings.HasSuffix(r.URL.Path, "/logs") {
		result, err = service.ReleaseLogs(r.Context(), tenant, id, release, r.URL.Query().Get("after"))
	} else {
		result, err = service.Release(r.Context(), tenant, id, release)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeJSONError(w, http.StatusNotFound, "release not found")
	case errors.Is(err, apps.ErrReleaseLogCursor):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		writeJSONError(w, http.StatusServiceUnavailable, "app hosting unavailable")
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}
}

// A private machine normally looks absent to a key. Once the owned
// machine is resolved, production app writes have an explicit 403 contract.
func (s *Server) privateProductionWrite(r *http.Request, tenant, id string) bool {
	host := s.sandboxApps
	if host == nil || host.Projects.For(tenant) == nil || (host.CanaryTenant != "" && host.CanaryTenant != tenant) ||
		(r.Method != http.MethodPost && r.Method != http.MethodDelete) {
		return false
	}
	path := r.URL.Path
	if !strings.HasPrefix(path, "/v1/sandbox/instances/") || !(strings.HasSuffix(path, "/app") || strings.HasSuffix(path, "/app/variables/detach")) {
		return false
	}
	return errors.Is(host.Projects.CheckWrite(r.Context(), nil, tenant, id, nil, r.Method == http.MethodDelete), projects.ErrForbidden)
}
