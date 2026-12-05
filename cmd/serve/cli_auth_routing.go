package serve

import (
	"net/http"
	"strings"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/gorilla/mux"
)

// managedCLIAuthRouting keeps the managed CLI issuer on the platform auth
// service. Gorilla chooses the first matching route, so registering a proxy
// after builtin auth does not override the local issuer. Middleware dispatches
// these bounded routes regardless of which auth handler registered first.
// Browser instance sessions and standalone self-hosted CLI auth stay local.
func managedCLIAuthRouting(managed bool, issuer http.Handler) mux.MiddlewareFunc {
	return func(next http.Handler) http.Handler {
		if !managed {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isCLIAuthRoute(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == oauthMetadataPath {
				// Browser (PKCE) login cannot complete on an instance host.
				// The cloud issuer identifies the browser by the cloud sign-in
				// cookie, which is scoped to the cloud app host and never sent
				// here, so /oauth/authorize can only send the browser back to
				// sign-in. Without metadata the CLI uses device login, which
				// is approved on the cloud app where that cookie is present.
				http.NotFound(w, r)
				return
			}
			if issuer == nil {
				http.Error(w, "CLI authorization service unavailable", http.StatusServiceUnavailable)
				return
			}
			if strings.TrimSpace(r.Host) == "" {
				http.Error(w, "CLI authorization requires an instance host", http.StatusBadRequest)
				return
			}
			// The cloud issuer resolves the instance from X-Forwarded-Host.
			// Bind it to the actual request host, never a caller's override.
			forwarded := r.Clone(r.Context())
			// Remove caller-nominated hop headers before setting the protected
			// origin. ReverseProxy otherwise removes them after its Director,
			// letting Connection erase the managed selector on creation.
			for _, connection := range forwarded.Header.Values("Connection") {
				for _, name := range strings.Split(connection, ",") {
					forwarded.Header.Del(strings.TrimSpace(name))
				}
			}
			forwarded.Header.Del("Connection")
			forwarded.Header.Set("X-Forwarded-Host", r.Host)
			forwarded.Header.Set(deviceauth.ManagedInstanceHostHeader, r.Host)
			forwarded.Header.Del("Forwarded")
			proto := "http"
			if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
				proto = "https"
			}
			forwarded.Header.Set("X-Forwarded-Proto", proto)
			issuer.ServeHTTP(w, forwarded)
		})
	}
}

const oauthMetadataPath = "/.well-known/oauth-authorization-server"

func isCLIAuthRoute(path string) bool {
	switch path {
	case oauthMetadataPath, "/oauth/authorize", "/oauth/token", "/oauth/revoke",
		"/everstack.auth.v1.AuthService/CreateDeviceAuthorization",
		"/everstack.auth.v1.AuthService/ExchangeDeviceCode",
		"/everstack.auth.v1.AuthService/ApproveDeviceAuthorization",
		"/everstack.auth.v1.AuthService/GetDeviceAuthorizationStatus":
		return true
	default:
		return false
	}
}
