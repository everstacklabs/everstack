package serve

import (
	"context"
	"net/http"
	"strings"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/jmoiron/sqlx"

	openaiapi "github.com/everstacklabs/everstack/internal/agents/openaiapi"
	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// withRawDeviceTokenAuth lets a route registered directly on the router accept
// the CLI login token (`evs login`) in addition to the session cookie and API
// key that router-level middleware already verify.
//
// It never grants access by itself: it only installs a verified identity for
// a valid device token, and next must still refuse a request that carries no
// verified principal. A request that is already verified is passed through
// untouched, so an API key sent as a Bearer is not re-read as a device token.
// Anything that is not a candidate device token also passes through, to be
// refused by next.
func withRawDeviceTokenAuth(next http.Handler, tokens *deviceauth.TokenManager, db, policyDB *sqlx.DB) http.Handler {
	if tokens == nil || db == nil {
		return next
	}
	device := openaiapi.WithDeviceTokenAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The credential was authenticated inside the raw handler. Apply the
		// same declaration as a cookie authenticated before router dispatch.
		rule, ok := r.Context().Value(rawPermissionKey{}).(rawPermission)
		if !ok {
			rule = rawPermission{identifier: "unclassified raw route", permission: "unclassified"}
		}
		if rule.permit(w, r, policyDB) {
			next.ServeHTTP(w, r)
		}
	}), tokens, db, policyDB)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if contextkeys.HasVerifiedTenantPrincipal(r.Context()) {
			next.ServeHTTP(w, r)
			return
		}
		authorization := r.Header.Get(common.Authorization)
		bearer := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		if !strings.HasPrefix(authorization, "Bearer ") || bearer == "" || apikeylib.HasIssuedKeyPrefix(bearer) {
			next.ServeHTTP(w, r)
			return
		}
		device.ServeHTTP(w, r)
	})
}

type rawPermissionKey struct{}
type rawPermission struct {
	identifier, permission    string
	hostingOnly, capabilities bool
	// newPath routes answer an unlisted instance exactly as an unknown
	// path, headers included; they say no-store only past that gate.
	newPath   bool
	instances projects.Instances
}

// newHostingPath is a route behind the scopes or Deployments switch: a path
// master never had. registerHostingRoutes checks every such route is here.
func newHostingPath(template string) bool {
	return strings.HasPrefix(template, "/v1/hosting/scopes/") || template == "/v1/hosting/me/visit"
}

// Apply the same rollout boundary to credentials verified before dispatch
// and to device logins authenticated inside a raw handler.
func (rule rawPermission) permit(w http.ResponseWriter, r *http.Request, db *sqlx.DB) bool {
	ctx := r.Context()
	if rule.hostingOnly && contextkeys.HasVerifiedTenantPrincipal(ctx) && !rule.instances.Contains(contextkeys.GetTenantID(ctx)) {
		if !rule.newPath {
			w.Header().Set("Cache-Control", "no-store")
		}
		http.NotFound(w, r)
		return false
	}
	if rule.newPath {
		w.Header().Set("Cache-Control", "no-store")
	}
	if rule.capabilities && contextkeys.IsDashboardUser(ctx) {
		// This endpoint projects the verified permission itself. A missing
		// read decision produces an entirely disabled capabilities object.
		return true
	}
	return entryaccess.PermitHTTP(w, r, db, rule.identifier, rule.permission)
}

func withRawPermission(db *sqlx.DB, template, permission string, next http.Handler) http.Handler {
	return withRawInstancePermission(db, template, permission, next, nil)
}

func withRawInstancePermission(db *sqlx.DB, template, permission string, next http.Handler, instances projects.Instances) http.Handler {
	const capabilities = "/v1/hosting/capabilities"
	hostingOnly := hostingOnlyRoute(template) && template != capabilities
	newPath := newHostingPath(template)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(template, "/v1/hosting/") && !newPath {
			w.Header().Set("Cache-Control", "no-store")
		}
		method := r.Method
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
		default:
			method = "other"
		}
		rule := rawPermission{identifier: method + " " + template, permission: permission, instances: instances,
			hostingOnly:  hostingOnly || (template == "/v1/sandbox/app-services" && method == "GET" && r.URL.Query().Get("connections") == "1"),
			capabilities: template == capabilities && method == "GET", newPath: newPath}
		if rule.permit(w, r, db) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), rawPermissionKey{}, rule)))
		}
	})
}
