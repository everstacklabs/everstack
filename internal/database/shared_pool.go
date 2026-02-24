package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

// OpenShared creates a tenant-aware *Conn backed by a custom driver.Connector
// that intercepts every query to SET search_path based on context.
//
// When a request carries a tenant schema (via WithTenantSchema), the driver
// automatically issues SET search_path before each query/exec on the underlying
// connection. This is transparent to all handler code that uses *sqlx.DB.
//
// Self-hosted callers should continue using Open() — this function is
// only needed for the shared/multi-tenant gateway.
func OpenShared(ctx context.Context, cfg Config, defaultSchema string) (*Conn, error) {
	pgxCfg, err := pgx.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("shared pool: parse dsn: %w", err)
	}

	// Set default search_path in connection parameters
	if pgxCfg.RuntimeParams == nil {
		pgxCfg.RuntimeParams = make(map[string]string)
	}
	pgxCfg.RuntimeParams["search_path"] = defaultSchema + ", public"

	// Get the pgx stdlib connector
	underlying := stdlib.GetConnector(*pgxCfg)

	// Wrap with our tenant-aware connector
	connector := &tenantConnector{
		underlying:    underlying,
		defaultSchema: defaultSchema,
	}

	// Create sql.DB from our custom connector
	sqlDB := sql.OpenDB(connector)
	db := sqlx.NewDb(sqlDB, "pgx")

	if cfg.MaxOpen > 0 {
		db.SetMaxOpenConns(cfg.MaxOpen)
	}
	if cfg.MaxIdle > 0 {
		db.SetMaxIdleConns(cfg.MaxIdle)
	}
	if cfg.MaxLifetime > 0 {
		db.SetConnMaxLifetime(cfg.MaxLifetime)
	}

	logger.WithFields("default_schema", defaultSchema).Warn("shared pool: opened with TENANT-AWARE driver connector (v2)")

	return &Conn{
		Type: TypePostgres,
		RW:   db,
		CloseF: func(_ context.Context) error {
			return db.Close()
		},
	}, nil
}

// tenantConnector wraps the pgx stdlib connector and returns tenant-aware
// connections that set search_path based on context.
type tenantConnector struct {
	underlying    driver.Connector
	defaultSchema string
}

func (c *tenantConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.underlying.Connect(ctx)
	if err != nil {
		return nil, err
	}
	logger.Debug("tenant driver: new connection created")
	return &tenantDriverConn{
		inner:         conn,
		defaultSchema: c.defaultSchema,
		currentSchema: c.defaultSchema,
	}, nil
}

func (c *tenantConnector) Driver() driver.Driver {
	return c.underlying.Driver()
}

// tenantDriverConn wraps a pgx stdlib driver.Conn to intercept queries and
// set search_path based on context before each operation.
//
// IMPORTANT: We do NOT embed driver.Conn. Instead, we hold it as a named field
// and explicitly delegate all interface methods. This avoids Go's method
// promotion rules from accidentally shadowing our interceptor methods when
// the underlying conn also implements QueryerContext/ExecerContext.
type tenantDriverConn struct {
	inner         driver.Conn
	defaultSchema string
	currentSchema string
}

// ensureSchema checks context for a tenant schema and sets search_path if it
// differs from the current one on this connection.
func (c *tenantDriverConn) ensureSchema(ctx context.Context) error {
	schema := TenantSchemaFromContext(ctx)
	if schema == "" {
		schema = c.defaultSchema
	}
	if schema == c.currentSchema {
		return nil
	}

	execer, ok := c.inner.(driver.ExecerContext)
	if !ok {
		return fmt.Errorf("underlying driver.Conn does not implement ExecerContext")
	}

	setQuery := fmt.Sprintf("SET search_path TO %s, public", pgSanitizeIdentifier(schema))
	logger.WithFields("from", c.currentSchema, "to", schema).Warn("tenant driver: switching search_path")
	_, err := execer.ExecContext(ctx, setQuery, []driver.NamedValue{})
	if err != nil {
		return fmt.Errorf("set tenant search_path to %s: %w", schema, err)
	}
	c.currentSchema = schema
	return nil
}

// --- driver.Conn interface (required) ---

func (c *tenantDriverConn) Prepare(query string) (driver.Stmt, error) {
	return c.inner.Prepare(query)
}

func (c *tenantDriverConn) Close() error {
	return c.inner.Close()
}

func (c *tenantDriverConn) Begin() (driver.Tx, error) {
	//nolint:staticcheck // required by driver.Conn interface
	return c.inner.Begin()
}

// --- driver.QueryerContext ---

func (c *tenantDriverConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.ensureSchema(ctx); err != nil {
		return nil, err
	}
	return c.inner.(driver.QueryerContext).QueryContext(ctx, query, args)
}

// --- driver.ExecerContext ---

func (c *tenantDriverConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.ensureSchema(ctx); err != nil {
		return nil, err
	}
	return c.inner.(driver.ExecerContext).ExecContext(ctx, query, args)
}

// --- driver.ConnPrepareContext ---

func (c *tenantDriverConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if err := c.ensureSchema(ctx); err != nil {
		return nil, err
	}
	return c.inner.(driver.ConnPrepareContext).PrepareContext(ctx, query)
}

// --- driver.ConnBeginTx ---

func (c *tenantDriverConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := c.ensureSchema(ctx); err != nil {
		return nil, err
	}
	return c.inner.(driver.ConnBeginTx).BeginTx(ctx, opts)
}

// --- driver.SessionResetter ---

func (c *tenantDriverConn) ResetSession(ctx context.Context) error {
	if c.currentSchema != c.defaultSchema {
		if execer, ok := c.inner.(driver.ExecerContext); ok {
			_, _ = execer.ExecContext(ctx,
				fmt.Sprintf("SET search_path TO %s, public", pgSanitizeIdentifier(c.defaultSchema)),
				[]driver.NamedValue{},
			)
			c.currentSchema = c.defaultSchema
		}
	}
	if sr, ok := c.inner.(driver.SessionResetter); ok {
		return sr.ResetSession(ctx)
	}
	return nil
}

// --- driver.Validator ---

func (c *tenantDriverConn) IsValid() bool {
	if v, ok := c.inner.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

// --- driver.Pinger ---

func (c *tenantDriverConn) Ping(ctx context.Context) error {
	if p, ok := c.inner.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

// --- driver.NamedValueChecker ---

func (c *tenantDriverConn) CheckNamedValue(nv *driver.NamedValue) error {
	if checker, ok := c.inner.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

// pgSanitizeIdentifier ensures a schema name contains only safe characters
// to prevent SQL injection in SET search_path statements.
func pgSanitizeIdentifier(id string) string {
	out := make([]byte, 0, len(id))
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return "public"
	}
	return string(out)
}

// ---------------------------------------------------------------------------
// ClickHouse: shared single-database mode with tenant_id column filtering.
// No per-tenant USE {database} switching needed.
// ---------------------------------------------------------------------------
