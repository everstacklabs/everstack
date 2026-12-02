package middleware

import (
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"net/http"
	"strings"
)

// WrapResolvedHTTP guards requests authenticated by outer tenant middleware.
// Connect and unauthenticated routes resolve policy after their own auth.
func WrapResolvedHTTP(next http.Handler) http.Handler {
	guarded := retention.WrapHTTP(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/everstack.") || (tenant.ConfigFromContext(r.Context()) == nil && !contextkeys.IsTenantAuthenticated(r.Context())) {
			next.ServeHTTP(w, r)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}
