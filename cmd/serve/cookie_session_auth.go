package serve

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
)

// cookieSessionCookieAliases mirrors tenant_middleware.tenantSessionCookieAliases
// in the services binary. The gateway accepts the same set so a session
// minted by either pod is honored on the same browser.
var cookieSessionCookieAliases = []string{
	"es_tenant_session",
	"es_everstack_session",
	"everstack_session",
}

func cookieSessionAuthMiddleware(dbFn func() *sqlx.DB) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Cheap short-circuits first so we never call dbFn() (or
			// hit the DB) on requests that don't need enrichment.
			if uid := contextkeys.CloudUserIDFromContext(r.Context()); uid != "" {
				next.ServeHTTP(w, r)
				return
			}
			token := readSessionToken(r)
			if token == "" {
				next.ServeHTTP(w, r)
				return
			}
			db := dbFn()
			if db == nil {
				next.ServeHTTP(w, r)
				return
			}

			// Bound the lookup so a slow DB doesn't add latency to
			// every request. 1s matches the tenant_middleware's
			// session lookup deadline, which has held in prod.
			lookupCtx, cancel := context.WithTimeout(r.Context(), 1*time.Second)
			defer cancel()

			var userID string
			err := db.GetContext(lookupCtx, &userID,
				`SELECT user_id::text FROM everstack.sessions
				 WHERE token = $1 AND expires_at > NOW() LIMIT 1`, token)
			if err != nil {
				if err != sql.ErrNoRows {
					logger.WithError(err).Debug("cookie_session_auth: lookup failed (non-row)")
				}
				next.ServeHTTP(w, r)
				return
			}
			if userID == "" {
				next.ServeHTTP(w, r)
				return
			}

			// Mark the request as tenant-authenticated so the API-key
			// interceptor accepts it without an explicit API key.
			// Without this, every cookie-only RPC fails with "API key
			// required" — the UI surfaces that as sandboxError →
			// "Reconnecting to sandbox..." indefinitely.
			ctx = contextkeys.WithTenantAuthenticated(ctx)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// readSessionToken returns the first session-cookie value found, trying
// each alias in priority order. Browsers may send multiple cookies with
// the same name when a domain migration is in progress — we don't try to
// disambiguate, the first valid one is enough for user_id resolution.
func readSessionToken(r *http.Request) string {
	for _, name := range cookieSessionCookieAliases {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}
