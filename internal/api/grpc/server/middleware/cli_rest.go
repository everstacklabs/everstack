package middleware

import (
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/api/surfaceauth"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/jmoiron/sqlx"
)

// WithSandboxCLIAuth runs before HTTP API-key validation, which still owns
// key and session requests. The JSON gateway calls AgentsService directly,
// so perform both Connect's authentication and its procedure authorization.
func WithSandboxCLIAuth(next http.Handler, tokens *deviceauth.TokenManager, authDB, entryDB *sqlx.DB) http.Handler {
	if tokens == nil || authDB == nil {
		return next
	}
	i := &APIKeyConnectInterceptor{cliTokens: tokens, cliAuthDB: authDB}
	i.SetEntryAuthorizationDB(entryDB)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get(common.Authorization), "Bearer ")
		if !ok || apikey.HasIssuedKeyPrefix(strings.TrimSpace(token)) || contextkeys.HasVerifiedTenantPrincipal(r.Context()) {
			next.ServeHTTP(w, r)
			return
		}
		proc, ok := surfaceauth.SandboxProcedure(r.Method, r.URL.Path)
		if !ok || !isCLIBearerProcedure(proc) || r.Header.Get("X-HTTP-Method-Override") != "" || len(r.Header.Values(common.Authorization)) != 1 ||
			common.GetHTTPHeader(r.Header, common.EverstackApiKey, common.LegacyMFApiKey, common.LegacyEverstackApiKey) != "" {
			next.ServeHTTP(w, r)
			return
		}
		ctx, err := i.applyCLIBearerContext(r.Context(), r.Header, proc, correlation.GetCorrelationID(r.Context()))
		if err == nil {
			err = i.authorizeProcedure(ctx, proc)
		}
		if err != nil {
			switch connect.CodeOf(err) {
			case connect.CodePermissionDenied:
				http.Error(w, "Your role does not allow this sandbox operation.", http.StatusForbidden)
			case connect.CodeUnavailable:
				http.Error(w, "Authorization unavailable, retry shortly.", http.StatusServiceUnavailable)
			default:
				http.Error(w, "Invalid or expired CLI login. Run evs login to sign in again.", http.StatusUnauthorized)
			}
			return
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
