// Package keyidentity migrates persisted API-key principals after compatible readers roll out.
package keyidentity

import (
	"context"
	"fmt"

	identity "github.com/everstacklabs/everstack/internal/lib/keyidentity"
	"github.com/jmoiron/sqlx"
)

type identityField struct{ table, column, tenant string }

// Static identifiers only; no operator or request input is interpolated in SQL.
var fields = []identityField{
	{"user_ssh_keys", "user_id", "tenant_id"},
	{"sandbox_ssh_access", "user_id", "tenant_id"},
	{"sandbox_ssh_access", "granted_by", "tenant_id"},
	{"sandbox_ssh_tokens", "created_by", "tenant_id"},
	{"agent_deployments", "deployed_by", "tenant_id::text"},
	{"openai_agent_sessions", "created_by", "instance_id"},
	{"openai_agent_tool_approvals", "requested_by", "instance_id"},
	{"openai_agent_tool_approvals", "resolved_by", "instance_id"},
}

type Inventory struct {
	MappedLegacy   int64 `db:"mapped_legacy" json:"mapped_legacy"`
	UnmappedLegacy int64 `db:"unmapped_legacy" json:"unmapped_legacy"`
}

func InventoryPrincipals(ctx context.Context, db *sqlx.DB) (Inventory, error) {
	var total Inventory
	for _, f := range fields {
		var count Inventory
		q := fmt.Sprintf(`SELECT
 COUNT(*) FILTER (WHERE %s<>canonical_api_key_principal(%s,%s)) AS mapped_legacy,
 COUNT(*) FILTER (WHERE %s ~ '^(user_[A-Za-z0-9_-]{12}|apikey:[A-Za-z0-9_-]{43})$'
 AND %s=canonical_api_key_principal(%s,%s)) AS unmapped_legacy FROM %s`,
			f.column, f.tenant, f.column, f.column, f.column, f.tenant, f.column, f.table)
		if err := db.GetContext(ctx, &count, q); err != nil {
			return total, fmt.Errorf("identity inventory failed for %s", f.table)
		}
		total.MappedLegacy += count.MappedLegacy
		total.UnmappedLegacy += count.UnmappedLegacy
	}
	return total, nil
}

type alias struct {
	Tenant    string `db:"tenant_id"`
	Alias     string `db:"alias"`
	Principal string `db:"principal"`
}

// BackfillPrincipals commits bounded batches of aliases. Each alias's ownership
// and audit columns move in one transaction. Repeating it preserves stable rows.
func BackfillPrincipals(ctx context.Context, db *sqlx.DB, batch int) (int64, error) {
	if err := identity.Validate(); err != nil {
		return 0, err
	}
	if !identity.Enabled() || batch < 1 || batch > 1000 {
		return 0, fmt.Errorf("stable identity writes and a batch between 1 and 1000 are required")
	}
	var changed int64
	tenantCursor, aliasCursor := "", ""
	for {
		tx, err := db.BeginTxx(ctx, nil)
		if err != nil {
			return changed, fmt.Errorf("identity backfill transaction unavailable")
		}
		var rows []alias
		err = tx.SelectContext(ctx, &rows, `SELECT tenant_id,alias,principal FROM api_key_identity_aliases
 WHERE (tenant_id,alias)>($1,$2) ORDER BY tenant_id,alias LIMIT $3 FOR UPDATE`, tenantCursor, aliasCursor, batch)
		var count int64
		if err == nil {
			for _, row := range rows {
				n, updateErr := migrateAlias(ctx, tx, row)
				if updateErr != nil {
					err = updateErr
					break
				}
				count += n
			}
		}
		if err != nil {
			tx.Rollback()
			return changed, fmt.Errorf("identity backfill batch failed; completed batches are retained")
		}
		if err := tx.Commit(); err != nil {
			return changed, fmt.Errorf("identity backfill commit failed; completed batches are retained")
		}
		changed += count
		if len(rows) < batch {
			return changed, nil
		}
		last := rows[len(rows)-1]
		tenantCursor, aliasCursor = last.Tenant, last.Alias
	}
}

func migrateAlias(ctx context.Context, tx *sqlx.Tx, row alias) (int64, error) {
	// A user can already have both legacy and stable grants during rollout.
	// Merge only grants for the exact same tenant and sandbox; never broaden one.
	result, err := tx.ExecContext(ctx, `DELETE FROM sandbox_ssh_access old USING sandbox_ssh_access current
 WHERE old.tenant_id=$1 AND old.user_id=$2 AND current.tenant_id=old.tenant_id
 AND current.sandbox_id=old.sandbox_id AND current.user_id=$3`, row.Tenant, row.Alias, row.Principal)
	if err != nil {
		return 0, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	for _, f := range fields {
		q := fmt.Sprintf(`UPDATE %s SET %s=$3 WHERE %s=$1 AND %s=$2`, f.table, f.column, f.tenant, f.column)
		result, err = tx.ExecContext(ctx, q, row.Tenant, row.Alias, row.Principal)
		if err != nil {
			return 0, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		changed += n
	}
	return changed, nil
}
