package invoker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"

	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type FunctionLookup interface {
	GetFunctionByID(ctx context.Context, id, tenantID string) (*functionsquery.FunctionReadModel, error)
	GetFunctionByName(ctx context.Context, name, tenantID string, allowSingleTenantFallback bool) (*functionsquery.FunctionReadModel, error)
	ListEnabledFunctionNames(ctx context.Context, tenantID string, allowSingleTenantFallback bool) ([]string, error)
}

type DBFunctionLookup struct {
	db *sqlx.DB
}

func NewDBFunctionLookup(db *sqlx.DB) *DBFunctionLookup {
	return &DBFunctionLookup{db: db}
}

var singleTenant atomic.Bool

func SetSingleTenant(single bool) {
	singleTenant.Store(single)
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

func (l *DBFunctionLookup) GetFunctionByName(ctx context.Context, name, tenantID string, allowSingleTenantFallback bool) (*functionsquery.FunctionReadModel, error) {
	if tenantID == "" {
		return nil, ErrTenantRequired
	}
	var fn functionsquery.FunctionReadModel
	err := l.db.GetContext(ctx, &fn, `SELECT `+functionsquery.FunctionReadColumns+` FROM functions
		WHERE name = $1 AND tenant_id = $2 AND enabled = true
	`, name, tenantID)
	if errors.Is(err, sql.ErrNoRows) && allowSingleTenantFallback && singleTenant.Load() {
		var rows []functionsquery.FunctionReadModel
		if err = l.db.SelectContext(ctx, &rows, `SELECT `+functionsquery.FunctionReadColumns+` FROM functions WHERE name = $1 AND enabled = true LIMIT 2
		`, name); err != nil {
			return nil, err
		}
		if len(rows) != 1 {
			return nil, sql.ErrNoRows
		}
		return &rows[0], nil
	}
	if err != nil {
		return nil, err
	}
	return &fn, nil
}

func (l *DBFunctionLookup) ListEnabledFunctionNames(ctx context.Context, tenantID string, allowSingleTenantFallback bool) ([]string, error) {
	var names []string
	if allowSingleTenantFallback && singleTenant.Load() {
		err := l.db.SelectContext(ctx, &names, `
			SELECT DISTINCT name FROM functions WHERE enabled = true ORDER BY name
		`)
		return names, err
	}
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
