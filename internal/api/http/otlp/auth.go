package otlp

import (
	"net/http"

	"github.com/everstacklabs/everstack/internal/database"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// TenantResolver resolves an inbound OTLP request to a tenant ID from its
// Everstack API key. Satisfied by *mcpserverauth.APIKeyAuthenticator.
type TenantResolver interface {
	Authenticate(r *http.Request) (string, bool)
}

// WithTenantAuth resolves the tenant for an OTLP ingest request and injects it
// into the request context so the downstream receiver (and its tenant-stamped
// inserts) see a real tenant.
//
// Why this exists: the OTLP receivers are mounted on the shared gateway router,
// where the api-key interceptor rejects bare Bearer tokens. So we authenticate
// exactly the way the inbound MCP server does — resolve the tenant directly from
// the presented Everstack API key (Authorization: Bearer <key> /
// x-everstack-api-key), independent of host-based tenant resolution.
//
// The API key is resolved FIRST and is authoritative for who owns the ingested
// data. We must NOT trust a tenant that an upstream middleware put in the
// context: on a shared/managed gateway LocalScopeResolver injects a fallback
// tenant (the 00000000-…0001 self-hosted default) into every request, and
// honoring it would mis-attribute spans to the wrong tenant so they never show
// up under the real tenant in the dashboard. The context tenant is only used as
// a fallback when no API key is present (self-hosted standalone, where
// LocalScopeResolver legitimately injects the real local tenant id).
func WithTenantAuth(next http.Handler, auth TenantResolver) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// API key first — authoritative owner of the ingested data.
		if auth != nil {
			if tenantID, ok := auth.Authenticate(r); ok && tenantID != "" {
				ctx := contextkeys.WithTenantID(r.Context(), tenantID)
				ctx = database.WithTenantSchema(ctx, tenantID)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}
		// No usable key — fall back to a tenant resolved upstream (self-hosted
		// standalone mode).
		if contextkeys.GetTenantID(r.Context()) != "" || database.TenantSchemaFromContext(r.Context()) != "" {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "unauthorized: provide a valid Everstack API key as 'Authorization: Bearer <key>'", http.StatusUnauthorized)
	})
}
