package middleware

import (
	"net/http"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/api/tenancy"
)

type LocalTenantMiddleware struct {
	resolver *tenancy.LocalScopeResolver
}

func NewLocalTenantMiddleware(db *sqlx.DB, sharedMode bool) *LocalTenantMiddleware {
	return &LocalTenantMiddleware{resolver: tenancy.NewLocalScopeResolver(db, sharedMode)}
}

func (m *LocalTenantMiddleware) Wrap(next http.Handler) http.Handler {
	if next == nil {
		return nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m != nil && m.resolver != nil {
			r = r.WithContext(m.resolver.Inject(r.Context()))
		}
		next.ServeHTTP(w, r)
	})
}
