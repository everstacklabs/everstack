package apikey

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/jmoiron/sqlx"
)

func (h *ApiKeyByHashQueryHandler) lookupVersioned(ctx context.Context, q *GetApiKeyByHashQuery) (interface{}, error) {
	predicates := make([]string, 0, len(q.Candidates))
	args := make([]interface{}, 0, len(q.Candidates)*3)
	for _, candidate := range q.Candidates {
		n := len(args) + 1
		predicates = append(predicates, fmt.Sprintf("(hash IN ($%d,$%d) AND hash_version=$%d)", n, n+1, n+2))
		args = append(args, candidate.Hash, apikeylib.StoredHashPrefix+candidate.Hash, candidate.Version)
	}
	query := `SELECT id, name, hash, hash_version, type, sensitive_id, user_id, org_id, instance_id, surfaces, rate_limit_rpm, expires_at, created_at, updated_at FROM api_keys WHERE (` + strings.Join(predicates, " OR ") + `) AND COALESCE(revoked,FALSE)=FALSE AND ` + apikeylib.NotExpiredSQL
	read := func(db sqlx.QueryerContext, lock bool) (*APIKeyReadModel, error) {
		statement := query
		if lock {
			statement += " FOR UPDATE"
		}
		var row APIKeyReadModel
		err := sqlx.GetContext(ctx, db, &row, statement, args...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, errors.New("API key hash lookup unavailable")
		}
		if strings.HasPrefix(row.Hash, apikeylib.StoredHashPrefix) != (row.Surfaces != nil) {
			return nil, nil
		}
		if !q.CallerEnforces && !apikeylib.Allowed(row.Surfaces, q.Surface) {
			return nil, nil
		}
		row.Hash = strings.TrimPrefix(row.Hash, apikeylib.StoredHashPrefix)
		return &row, nil
	}
	row, err := read(h.db, false)
	if err != nil || row == nil {
		return nil, err
	}
	writer := q.Candidates[0]
	if row.HashVersion >= writer.Version {
		return *row, nil
	}

	// Revalidate under a row lock: revocation or another upgrade can commit
	// between the lookup and mutation. All state changes commit together.
	tx, err := h.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, errors.New("API key hash upgrade unavailable")
	}
	defer tx.Rollback()
	row, err = read(tx, true)
	if err != nil || row == nil {
		return nil, err
	}
	if row.HashVersion < writer.Version {
		stored := apikeylib.StoredHash(writer.Hash, row.Surfaces)
		_, err = tx.ExecContext(ctx, `INSERT INTO api_key_hash_upgrades (key_id,hash,hash_version) VALUES ($1,$2,$3)
            ON CONFLICT (key_id) DO UPDATE SET hash=EXCLUDED.hash,hash_version=EXCLUDED.hash_version,upgraded_at=now()
            WHERE api_key_hash_upgrades.hash_version < EXCLUDED.hash_version`, row.ID, stored, writer.Version)
		if err != nil {
			return nil, errors.New("API key hash upgrade unavailable")
		}
		// The ledger can be newer after a projection rebuild. Never lower it.
		_, err = tx.ExecContext(ctx, `UPDATE api_keys SET hash=u.hash,hash_version=u.hash_version,updated_at=now()
            FROM api_key_hash_upgrades u WHERE api_keys.id=u.key_id AND api_keys.id=$1`, row.ID)
		if err != nil {
			return nil, errors.New("API key hash upgrade unavailable")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("API key hash upgrade unavailable")
	}
	return *row, nil
}
