package invoker

import (
	"context"
	"database/sql"
	"fmt"

	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type FunctionLookup interface {
	GetFunctionByID(ctx context.Context, id, tenantID string) (*functionsquery.FunctionReadModel, error)
	GetFunctionByName(ctx context.Context, name, tenantID string) (*functionsquery.FunctionReadModel, error)
	ListEnabledFunctionNames(ctx context.Context, tenantID string) ([]string, error)
}

type DBFunctionLookup struct {
	db *sqlx.DB
}

func NewDBFunctionLookup(db *sqlx.DB) *DBFunctionLookup {
	return &DBFunctionLookup{db: db}
}

func (l *DBFunctionLookup) GetFunctionByID(ctx context.Context, id, tenantID string) (*functionsquery.FunctionReadModel, error) {
	if tenantID == "" {
		return nil, ErrTenantRequired
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil, sql.ErrNoRows
	}
	var fn functionsquery.FunctionReadModel
	if err := l.db.GetContext(ctx, &fn, `SELECT `+functionsquery.FunctionReadColumns+` FROM functions
		WHERE id = $1 AND tenant_id = $2
	`, id, tenantID); err != nil {
		return nil, err
	}
	return &fn, nil
}

// GetFunctionByName resolves an enabled function by name inside tenantID
// only. There is no other scope on any deployment: a function registered
// under another tenant id is not found, whatever kind of gateway this is.
func (l *DBFunctionLookup) GetFunctionByName(ctx context.Context, name, tenantID string) (*functionsquery.FunctionReadModel, error) {
	if tenantID == "" {
		return nil, ErrTenantRequired
	}
	var fn functionsquery.FunctionReadModel
	if err := l.db.GetContext(ctx, &fn, `SELECT `+functionsquery.FunctionReadColumns+` FROM functions
		WHERE name = $1 AND tenant_id = $2 AND enabled = true
	`, name, tenantID); err != nil {
		return nil, err
	}
	return &fn, nil
}

// ListEnabledFunctionNames lists the enabled functions of tenantID only.
func (l *DBFunctionLookup) ListEnabledFunctionNames(ctx context.Context, tenantID string) ([]string, error) {
	var names []string
	if tenantID == "" {
		return nil, fmt.Errorf("function listing requires a tenant")
	}
	err := l.db.SelectContext(ctx, &names, `
		SELECT name FROM functions
		WHERE enabled = true AND tenant_id = $1
		ORDER BY name
	`, tenantID)
	return names, err
}
