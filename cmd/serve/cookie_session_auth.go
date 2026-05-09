package serve

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
)

// activeOrgHeader is the FE-supplied signal for which organization a
// multi-membership user wants to operate as. Mirrors the header
// `ExtractTenantID` already reads from gRPC metadata so the contract
// is symmetric between cookie auth and API-key auth.
const activeOrgHeader = "x-org-id"

// cookieSessionCookieAliases mirrors tenant_middleware.tenantSessionCookieAliases
// in the services binary. The gateway accepts the same set so a session
// minted by either pod is honored on the same browser.
var cookieSessionCookieAliases = []string{
	"es_tenant_session",
	"es_everstack_session",
	"everstack_session",
}

// cookieSessionAuthMiddleware enriches the request context with the cloud
// user's UUID, the tenant-authenticated flag, and the resolved tenant
// ID when a valid session cookie is present.
//
// Why this exists: the services pod runs the full TenantMiddleware which
// validates cloud sessions and sets CloudUserID + TenantAuthenticated +
// TenantID on context. The gateway pod (this binary) has no equivalent —
// cookie-authenticated requests landed here with cloud_user_id="" and
// resolveUserID fell through to "admin", AND the API-key interceptor
// rejected them outright because TenantAuthenticated was unset. Surface:
// "Reconnecting to sandbox..." in the agent chat tab because every
// GetSandboxInstance/etc. RPC came back with an auth error, which the
// FE renders as sandboxError.
//
// Tenant resolution: after the post-2026-05-06 P0 fix, handlers refuse
// any request whose context lacks a tenant id (no more body-supplied
// `tenant_id` fallback, no more "first org in DB" fallback in
// multi-tenant deployments). To keep cookie-authenticated browser
// traffic working, this middleware also looks up the user's
// organization memberships and picks the active one. See pickActiveOrg
// for the policy — it's intentionally strict: single-membership users
// auto-resolve, multi-membership users must send `x-org-id`, anything
// else leaves TenantID unset so the handler returns PermissionDenied
// (fail closed).
//
// Scope: this middleware sets CloudUserID + TenantAuthenticated +
// TenantID. It does NOT redirect on missing cookie, NOT mirror
// cookies, NOT touch shadow sessions — those belong to the full
// TenantMiddleware. We just stop the "cookie present but ignored" leak.
//
// db lookup query mirrors tenant_middleware.validateCloudSession:
//
//	SELECT user_id FROM everstack.sessions
//	WHERE token = $1 AND expires_at > NOW()
//
// db is resolved through the supplied accessor closure so the middleware
// can be installed before the DB pool is opened — the closure returns
// nil until the pool is ready, and on nil we just skip enrichment for
// that request.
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

			// Resolve the user's organization memberships. The handler
			// contract (post-2026-05-06 P0) is: tenant id MUST come from
			// context, never from the request body. If we don't put one
			// here, every list/get on a tenant-scoped table returns
			// PermissionDenied. We bound this to the same lookupCtx as
			// the session check so a slow DB doesn't double the latency.
			var memberships []string
			if err := db.SelectContext(lookupCtx, &memberships,
				`SELECT organization_id::text FROM everstack.organization_members
				 WHERE user_id = $1`, userID); err != nil {
				// Loud: a query failure here is the difference between a
				// signed-in user and a 403 on every RPC. We log at Warn
				// so the dev pod surfaces it without a debug-level
				// filter — this is the "why is the auth fix not
				// working?" diagnostic.
				logger.WithError(err).SetFields(
					"cloud_user_id", userID,
				).Warn("cookie_session_auth: membership lookup failed — request will land without tenant context")
				// Fall through with empty memberships. pickActiveOrg
				// returns ok=false, which leaves TenantID unset and
				// makes the handler 403 — preferable to silently
				// inheriting a stranger's tenant.
			}
			headerOrg := r.Header.Get(activeOrgHeader)
			tenantID, ok := pickActiveOrg(memberships, headerOrg)
			if !ok {
				// Same diagnostic intent: when a cookie validates but
				// we can't pin a tenant, log enough to tell why. The
				// three buckets are: zero memberships (account
				// misconfigured), multi-membership without a header
				// (FE didn't send x-org-id), and header mismatch
				// (stale FE state or forged header). Each looks the
				// same to the user — `permission_denied` — but the
				// cause is different.
				logger.WithFields(
					"cloud_user_id", userID,
					"membership_count", len(memberships),
					"header_org_present", headerOrg != "",
				).Warn("cookie_session_auth: tenant unresolved — handler will return PermissionDenied")
			}

			// Mark the request as tenant-authenticated so the API-key
			// interceptor accepts it without an explicit API key.
			// Without this, every cookie-only RPC fails with "API key
			// required" — the UI surfaces that as sandboxError →
			// "Reconnecting to sandbox..." indefinitely.
			ctx = contextkeys.WithTenantAuthenticated(ctx)
			if tenantID != "" {
				ctx = contextkeys.WithTenantID(ctx, tenantID)
				ctx = database.WithTenantSchema(ctx, tenantID)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// pickActiveOrg returns the organization id this request should be
// scoped to, given the cookie-user's verified memberships and the
// FE-supplied "active org" header.
//
// Policy (intentionally strict — this is the post-P0 surface):
//
//   - 0 memberships → ("", false). Either the user belongs to no org or
//     the membership query failed; the handler must 403, not guess.
//   - Header set: only honored when it matches one of the verified
//     memberships. Mismatch → ("", false). The header is just a hint;
//     the trust anchor is the membership query (`WHERE user_id = $1`),
//     never client-supplied data.
//   - Header empty + exactly one membership → that membership.
//   - Header empty + multiple memberships → ("", false). Picking
//     "first by joined_at" is the same shape as the P0 fallback that
//     leaked a stranger's tenant — we do NOT reintroduce it.
//
// Multi-membership users therefore MUST send `x-org-id`. Today the
// admin FE has only a single-org concept (use-auth.ts always reads
// `organizations[0]`), so the membership-of-one branch covers every
// real user; the strict multi-org branch is a guardrail for the day
// the FE adds an org switcher.
func pickActiveOrg(memberships []string, headerOrg string) (string, bool) {
	if len(memberships) == 0 {
		return "", false
	}
	headerOrg = strings.TrimSpace(headerOrg)
	if headerOrg != "" {
		for _, m := range memberships {
			if m == headerOrg {
				return m, true
			}
		}
		// Header set but doesn't match any verified membership. Fail
		// closed — never silently fall back to a different membership,
		// even if the user has only one. A mismatched header signals
		// stale FE state at best, a forged header at worst.
		return "", false
	}
	if len(memberships) == 1 {
		return memberships[0], true
	}
	return "", false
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
