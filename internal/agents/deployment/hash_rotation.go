package deployment

import (
	"context"
	"errors"
	"fmt"
	"strings"

	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/jmoiron/sqlx"
)

func (s *PostgresStore) lookupVersionedKey(ctx context.Context, candidates []apikeylib.HashCandidate) (*DeploymentKey, error) {
	var predicates []string
	var args []interface{}
	for _, c := range candidates {
		n := len(args) + 1
		predicates = append(predicates, fmt.Sprintf("(k.key_hash=$%d AND COALESCE(v.hash_version,0)=$%d)", n, n+1))
		args = append(args, c.Hash, c.Version)
	}
	query := `SELECT k.*,COALESCE(v.hash_version,0) AS hash_version FROM agent_deployment_keys k LEFT JOIN agent_deployment_key_hash_versions v ON v.key_id=k.id WHERE (` + strings.Join(predicates, " OR ") + `) AND k.is_active=TRUE AND (k.expires_at IS NULL OR k.expires_at>now())`
	read := func(db sqlx.QueryerContext) (*DeploymentKey, error) {
		var row DeploymentKey
		if err := sqlx.GetContext(ctx, db, &row, query, args...); err != nil {
			return nil, errors.New("deployment key unavailable or invalid")
		}
		return &row, nil
	}
	row, err := read(s.db)
	if err != nil {
		return nil, err
	}
	writer := candidates[0]
	if row.HashVersion >= writer.Version {
		return row, nil
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, errors.New("deployment key upgrade unavailable")
	}
	defer tx.Rollback()
	// Lock the key before a fresh statement reads the companion version. A
	// joined SELECT started before the lock wait can retain an old join snapshot.
	var locked string
	if err := tx.GetContext(ctx, &locked, `SELECT id FROM agent_deployment_keys WHERE id=$1 FOR UPDATE`, row.ID); err != nil {
		return nil, errors.New("deployment key upgrade unavailable")
	}
	row, err = read(tx)
	if err != nil {
		return nil, err
	}
	if row.HashVersion < writer.Version {
		if _, err := tx.ExecContext(ctx, `UPDATE agent_deployment_keys SET key_hash=$2 WHERE id=$1`, row.ID, writer.Hash); err != nil {
			return nil, errors.New("deployment key upgrade unavailable")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_deployment_key_hash_versions (key_id,hash_version) VALUES ($1,$2)
         ON CONFLICT (key_id) DO UPDATE SET hash_version=EXCLUDED.hash_version WHERE agent_deployment_key_hash_versions.hash_version < EXCLUDED.hash_version`, row.ID, writer.Version); err != nil {
			return nil, errors.New("deployment key upgrade unavailable")
		}
		row.KeyHash, row.HashVersion = writer.Hash, writer.Version
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("deployment key upgrade unavailable")
	}
	return row, nil
}
