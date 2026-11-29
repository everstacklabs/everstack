package encryption

import (
	"context"
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"
)

// CredentialInventory contains counts only, never row identifiers or secrets.
type CredentialInventory struct {
	Legacy    int64 `db:"legacy" json:"legacy"`
	Enveloped int64 `db:"enveloped" json:"enveloped"`
}

type credentialTable struct {
	table, tenant, referenceID, instance, first, second string
}

var credentialTables = []credentialTable{
	{"github_apps", "tenant_id", "app_id::text", "''", "private_key_encrypted", "webhook_secret_encrypted"},
	{"openai_agent_connections", "organization_id", "id::text", "instance_id", "credential_ref", "executor_credential_ref"},
}

func InventoryCredentials(ctx context.Context, db *sqlx.DB) (CredentialInventory, error) {
	var total CredentialInventory
	for _, table := range credentialTables {
		for _, field := range []string{table.first, table.second} {
			var counts CredentialInventory
			q := fmt.Sprintf(`SELECT COUNT(*) FILTER (WHERE %s <> '' AND %s NOT LIKE 'evscred:%%') AS legacy,
 COUNT(*) FILTER (WHERE %s LIKE 'evscred:%%') AS enveloped FROM %s`, field, field, field, table.table)
			if err := db.GetContext(ctx, &counts, q); err != nil {
				return total, fmt.Errorf("credential inventory failed for %s", table.table)
			}
			total.Legacy += counts.Legacy
			total.Enveloped += counts.Enveloped
		}
	}
	return total, nil
}

type credentialRow struct {
	ID          string `db:"id"`
	Tenant      string `db:"tenant"`
	ReferenceID string `db:"reference_id"`
	Instance    string `db:"instance"`
	First       string `db:"first_value"`
	Second      string `db:"second_value"`
}

// BackfillCredentials locks a bounded batch before reading it, so a concurrent
// credential update cannot be replaced by an older value. Completed batches are
// durable; retries verify current envelopes and leave them unchanged.
func BackfillCredentials(ctx context.Context, db *sqlx.DB, c *CredentialCipher, batchSize int) (int64, error) {
	if !c.WritesEnvelopes() || batchSize < 1 || batchSize > 1000 {
		return 0, ErrCredential
	}
	var changed int64
	for _, table := range credentialTables {
		cursor := ""
		for {
			count, next, done, err := backfillBatch(ctx, db, c, table, cursor, batchSize)
			if err != nil {
				return changed, fmt.Errorf("credential backfill failed for %s; completed batches are retained", table.table)
			}
			changed += count
			if done {
				break
			}
			cursor = next
		}
	}
	return changed, nil
}

func backfillBatch(ctx context.Context, db *sqlx.DB, c *CredentialCipher, table credentialTable, cursor string, limit int) (int64, string, bool, error) {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, "", false, err
	}
	defer tx.Rollback()
	q := fmt.Sprintf(`SELECT id::text AS id, %s AS tenant, %s AS reference_id, %s AS instance,
 COALESCE(%s,'') AS first_value, COALESCE(%s,'') AS second_value
 FROM %s WHERE id::text > $1 ORDER BY id::text LIMIT $2 FOR UPDATE`, table.tenant, table.referenceID, table.instance, table.first, table.second, table.table)
	var rows []credentialRow
	if err = tx.SelectContext(ctx, &rows, q, cursor, limit); err != nil {
		return 0, "", false, err
	}
	var changed int64
	for _, row := range rows {
		tenant := row.Tenant
		if table.table == "openai_agent_connections" {
			if strings.TrimSpace(row.Tenant) == "" || strings.TrimSpace(row.Instance) == "" {
				return 0, "", false, ErrCredential
			}
			tenant = Reference(row.Tenant, row.Instance)
		}
		values := []string{row.First, row.Second}
		for i, field := range []string{table.first, table.second} {
			old := values[i]
			if old == "" {
				continue
			}
			updated, rewrapped, err := c.RewrapFor(tenant, Reference(table.table, row.ReferenceID, field), old)
			if err != nil {
				return 0, "", false, err
			}
			if !rewrapped {
				continue
			}
			q = fmt.Sprintf("UPDATE %s SET %s=$1 WHERE id::text=$2", table.table, field)
			if _, err = tx.ExecContext(ctx, q, updated, row.ID); err != nil {
				return 0, "", false, err
			}
			changed++
		}
		cursor = row.ID
	}
	if err = tx.Commit(); err != nil {
		return 0, "", false, err
	}
	return changed, cursor, len(rows) < limit, nil
}
