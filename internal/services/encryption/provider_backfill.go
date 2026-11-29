package encryption

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
)

type providerCredentialTable struct {
	table, column, selectBatch string
}

var providerCredentialTables = []providerCredentialTable{
	{"provider_configurations", "api_key_encrypted", `SELECT id::text AS id, organization_id, provider_name AS record_name,
 '' AS parent_id, api_key_encrypted AS stored FROM provider_configurations
 WHERE id::text > $1 ORDER BY id::text LIMIT $2 FOR UPDATE`},
	{"provider_api_keys", "key_encrypted", `SELECT k.id::text AS id, c.organization_id, k.key_name AS record_name,
 k.provider_config_id::text AS parent_id, k.key_encrypted AS stored FROM provider_api_keys k
 JOIN provider_configurations c ON c.id=k.provider_config_id
 WHERE k.id::text > $1 ORDER BY k.id::text LIMIT $2 FOR UPDATE OF k`},
}

// InventoryProviderCredentials counts legacy plaintext and envelope fields.
// Only apply cryptographically validates them. Inactive and trial keys are included.
func InventoryProviderCredentials(ctx context.Context, db *sqlx.DB) (CredentialInventory, error) {
	var total CredentialInventory
	for _, table := range providerCredentialTables {
		var counts CredentialInventory
		q := fmt.Sprintf(`SELECT COUNT(*) FILTER (WHERE %s <> '' AND %s NOT LIKE 'evscred:%%') AS legacy,
 COUNT(*) FILTER (WHERE %s LIKE 'evscred:%%') AS enveloped FROM %s`, table.column, table.column, table.column, table.table)
		if err := db.GetContext(ctx, &counts, q); err != nil {
			return total, fmt.Errorf("provider credential inventory failed for %s", table.table)
		}
		total.Legacy += counts.Legacy
		total.Enveloped += counts.Enveloped
	}
	return total, nil
}

type providerCredentialRow struct {
	ID             string  `db:"id"`
	OrganizationID *string `db:"organization_id"`
	RecordName     string  `db:"record_name"`
	ParentID       string  `db:"parent_id"`
	Stored         string  `db:"stored"`
}

// BackfillProviderCredentials locks each bounded batch before reading values.
// A metadata or key replacement therefore cannot be overwritten by a stale read.
func BackfillProviderCredentials(ctx context.Context, db *sqlx.DB, c *ProviderCredentialCipher, batchSize int) (int64, error) {
	if !c.WritesEnvelopes() || batchSize < 1 || batchSize > 1000 {
		return 0, ErrCredential
	}
	var changed int64
	for _, table := range providerCredentialTables {
		cursor := ""
		for {
			count, next, done, err := backfillProviderBatch(ctx, db, c, table, cursor, batchSize)
			if err != nil {
				return changed, fmt.Errorf("provider credential backfill failed for %s; completed batches are retained", table.table)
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

func backfillProviderBatch(ctx context.Context, db *sqlx.DB, c *ProviderCredentialCipher, table providerCredentialTable, cursor string, limit int) (int64, string, bool, error) {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, "", false, err
	}
	defer tx.Rollback()
	var rows []providerCredentialRow
	if err := tx.SelectContext(ctx, &rows, table.selectBatch, cursor, limit); err != nil {
		return 0, "", false, err
	}
	var changed int64
	for _, row := range rows {
		owner, err := ProviderOwner(row.OrganizationID)
		if err != nil {
			return 0, "", false, err
		}
		reference := ProviderConfigurationReference(row.RecordName)
		if table.table == "provider_api_keys" {
			reference = ProviderPoolReference(row.ParentID, row.RecordName)
		}
		updated, rewrapped, err := c.RewrapFor(owner, reference, row.Stored)
		if err != nil {
			return 0, "", false, err
		}
		if rewrapped {
			q := fmt.Sprintf("UPDATE %s SET %s=$1 WHERE id::text=$2", table.table, table.column)
			if _, err := tx.ExecContext(ctx, q, updated, row.ID); err != nil {
				return 0, "", false, err
			}
			changed++
		}
		cursor = row.ID
	}
	if err := tx.Commit(); err != nil {
		return 0, "", false, err
	}
	return changed, cursor, len(rows) < limit, nil
}
