package alerts

import (
	"context"
	"crypto/sha256"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/jmoiron/sqlx"
)

func (s *PostgresStore) BeginSlackAuthorization(ctx context.Context, tenant, user, state string) error {
	hash := sha256.Sum256([]byte(state))
	return database.RunWithTenant(ctx, s.db, tenant, func(tx *sqlx.Tx) error {
		_, err := tx.ExecContext(ctx, `WITH expired AS (DELETE FROM alert_slack_authorizations WHERE tenant_id=$2 AND expires_at <= now())
        INSERT INTO alert_slack_authorizations(state_hash,tenant_id,user_id) VALUES($1,$2,$3)`, hash[:], tenant, user)
		return err
	})
}

func (s *PostgresStore) ConsumeSlackAuthorization(ctx context.Context, tenant, user, state string) (bool, error) {
	hash := sha256.Sum256([]byte(state))
	var consumed bool
	err := database.RunWithTenant(ctx, s.db, tenant, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, `DELETE FROM alert_slack_authorizations
        WHERE state_hash=$1 AND tenant_id=$2 AND user_id=$3 AND expires_at > now()`, hash[:], tenant, user)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		consumed = n == 1
		return err
	})
	return consumed, err
}
