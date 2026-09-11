package openaiapi

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/database"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

// WithDeviceTokenAuth accepts only Everstack's signed OAuth/device token. It
// rechecks current organization membership and instance ownership before
// installing request identity, so a valid but revoked or moved token fails
// closed. Other auth mechanisms pass through to the standard API-key/session
// middleware.
func WithDeviceTokenAuth(next http.Handler, tokens *deviceauth.TokenManager, db *sqlx.DB) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(auth, "Bearer ") {
			next.ServeHTTP(w, r)
			return
		}
		if tokens == nil || db == nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		identity, err := tokens.Verify(strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")))
		if err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		var role string
		if err = db.GetContext(ctx, &role, `SELECT COALESCE(role,'') FROM everstack.organization_members WHERE user_id=$1 AND organization_id=$2::uuid LIMIT 1`, identity.UserID, identity.OrganizationID); err != nil {
			if err == sql.ErrNoRows {
				http.Error(w, "Forbidden", http.StatusForbidden)
			} else {
				http.Error(w, "Authorization unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		tenantID := identity.OrganizationID
		requestCtx := r.Context()
		hostScope, hasHostScope := contextkeys.RequestInstanceScopeFromContext(requestCtx)
		if hasHostScope && hostScope.OrganizationID != identity.OrganizationID {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if hasHostScope && identity.InstanceID != "" && hostScope.InstanceID != identity.InstanceID {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if hasHostScope && identity.InstanceID == "" {
			identity.InstanceID = hostScope.InstanceID
		}
		if !hasHostScope && identity.InstanceID == "" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if identity.InstanceID != "" {
			var count int
			tenantID = identity.InstanceID
			if !hasHostScope {
				requestCtx = contextkeys.WithRequestInstanceScope(requestCtx, contextkeys.RequestInstanceScope{InstanceID: identity.InstanceID, OrganizationID: identity.OrganizationID, OrganizationSlug: identity.OrganizationSlug})
			}
		}
		requestCtx = contextkeys.WithUserID(requestCtx, identity.UserID)
		requestCtx = contextkeys.WithUserRole(requestCtx, role)
		requestCtx = contextkeys.WithTenantID(requestCtx, tenantID)
		requestCtx = contextkeys.WithTenantAuthenticated(requestCtx)
		requestCtx = database.WithTenantSchema(requestCtx, tenantID)
		next.ServeHTTP(w, r.WithContext(requestCtx))
	})
}
