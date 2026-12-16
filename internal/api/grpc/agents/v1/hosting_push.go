package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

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
		change, ok := decodePushChange(http.MaxBytesReader(w, r.Body, 4096))
		if !ok {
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

// Consent fields must be unambiguous. The default struct decoder accepts
// case aliases and silently replaces an earlier value on duplicate keys.
func decodePushChange(body io.Reader) (apps.PushChange, bool) {
	var c apps.PushChange
	data, err := io.ReadAll(body)
	if err != nil || !utf8.Valid(data) {
		return c, false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return c, false
	}
	fields := map[string]any{
		"enabled": &c.Enabled, "expected_revision": &c.Revision,
		"placement_id": &c.Placement, "expected_active_release_id": &c.Active, "settings_digest": &c.Digest,
		"installation_id": &c.Installation, "repository_id": &c.Repository, "branch": &c.Branch,
		"port": &c.Port, "other_port": &c.OtherPort, "confirm_production": &c.Confirmed,
	}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		var raw json.RawMessage
		if err != nil || !ok || fields[key] == nil || d.Decode(&raw) != nil || string(raw) == "null" ||
			json.Unmarshal(raw, fields[key]) != nil {
			return c, false
		}
		delete(fields, key)
	}
	end, err := d.Token()
	return c, err == nil && end == json.Delim('}') && d.Decode(new(any)) == io.EOF && c.Enabled != nil && c.Revision != nil
}
