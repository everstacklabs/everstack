package v1

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/httpcors"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
)

// HandlePushDeploy runs behind the raw instance gate and sandbox ownership
// middleware. Use only the canonical machine that the middleware verified.
func (s *Server) HandlePushDeploy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	svc := s.sandboxApps
	inst, ok := ResolvedSandboxFromContext(r.Context())
	if !svc.PushEnabled(tenant) || !ok || inst == nil || !(sandbox.TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
		http.NotFound(w, r)
		return
	}
	if status, msg := hostingOrigins.CookieWriteRejection(r, httpcors.WriteGuardOptions{RequireJSON: true}); status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	if r.URL.RawQuery != "" || (r.Method == http.MethodGet && r.ContentLength != 0) {
		writeHostingError(w, projects.ErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	var result apps.PushSettings
	var err error
	switch r.Method {
	case http.MethodGet:
		result, err = svc.GetPushSettings(ctx, tenant, inst.ID)
	case http.MethodPut:
		if !projects.Access(ctx, tenant).Production {
			writeHostingError(w, projects.ErrForbidden)
			return
		}
		var change apps.PushChange
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&change) != nil || dec.Decode(new(any)) != io.EOF {
			writeHostingError(w, projects.ErrInvalid)
			return
		}
		result, err = svc.PutPushSettings(ctx, tenant, inst.ID, change)
	default:
		http.NotFound(w, r)
		return
	}
	switch {
	case err == nil:
		writeHostingJSON(w, result)
	case errors.Is(err, apps.ErrPushInvalid):
		writeJSONError(w, 400, apps.ErrPushInvalid.Error())
	case errors.Is(err, github.ErrPushPrivate):
		writeJSONError(w, 403, github.ErrPushPrivate.Error())
	case errors.Is(err, apps.ErrPushConflict), errors.Is(err, github.ErrPushBinding):
		writeJSONError(w, 409, apps.ErrPushConflict.Error())
	case errors.Is(err, apps.ErrPushUnavailable), errors.Is(err, github.ErrRepositoryAccess):
		writeJSONError(w, 503, apps.ErrPushUnavailable.Error())
	default:
		writeHostingError(w, err)
	}
}
