package database

import (
	"context"

	pkgdb "github.com/everstacklabs/everstack/pkg/database"
	"github.com/jmoiron/sqlx"
)

// tenantConnCtxKey is the context key for a per-tenant scoped *sqlx.Conn.
// Deprecated: use WithTenantSchema + pgxpool hooks instead.
type tenantConnCtxKey struct{}

// WithTenantConn stores a tenant-scoped *sqlx.Conn in the context.
// Deprecated: use WithTenantSchema instead; the pgxpool hook approach
// sets search_path automatically per-query.
func WithTenantConn(ctx context.Context, conn *sqlx.Conn) context.Context {
	return context.WithValue(ctx, tenantConnCtxKey{}, conn)
}

// TenantConnFromContext retrieves the tenant-scoped *sqlx.Conn from context, or nil.
// Deprecated: see WithTenantConn.
func TenantConnFromContext(ctx context.Context) *sqlx.Conn {
	conn, _ := ctx.Value(tenantConnCtxKey{}).(*sqlx.Conn)
	return conn
}

// WithTenantSchema stores a tenant schema name in the context.
// The pgxpool BeforeAcquire hook reads this to SET search_path per-query.
// Delegates to pkg/database so the key type is shared across modules.
func WithTenantSchema(ctx context.Context, schema string) context.Context {
	return pkgdb.WithTenantSchema(ctx, schema)
}

// TenantSchemaFromContext retrieves the tenant schema name from context, or "".
// Delegates to pkg/database so the key type is shared across modules.
func TenantSchemaFromContext(ctx context.Context) string {
	return pkgdb.TenantSchemaFromContext(ctx)
}

// ClickHouse: shared single-database mode with tenant_id column filtering.
// No per-tenant USE {database} context keys needed.
