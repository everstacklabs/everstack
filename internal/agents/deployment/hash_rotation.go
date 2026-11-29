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
		predicates = append(predicates, fmt.Sprintf("(key_hash=$%d AND hash_version=$%d)", n, n+1))
		args = append(args, c.Hash, c.Version)
	}
	query := `SELECT * FROM agent_deployment_keys WHERE (` + strings.Join(predicates, " OR ") + `) AND is_active=TRUE AND (expires_at IS NULL OR expires_at>now())`
	read := func(db sqlx.QueryerContext, lock bool) (*DeploymentKey, error) {
		statement := query
		if lock {
			statement += " FOR UPDATE"
		}
		var row DeploymentKey
		if err := sqlx.GetContext(ctx, db, &row, statement, args...); err != nil {
			return nil, errors.New("deployment key unavailable or invalid")
		}
		return &row, nil
	}
	row, err := read(s.db, false)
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
	row, err = read(tx, true)
	if err != nil {
		return nil, err
	}
	if row.HashVersion < writer.Version {
		if _, err := tx.ExecContext(ctx, `UPDATE agent_deployment_keys SET key_hash=$2,hash_version=$3 WHERE id=$1`, row.ID, writer.Hash, writer.Version); err != nil {
			return nil, errors.New("deployment key upgrade unavailable")
		}
		row.KeyHash, row.HashVersion = writer.Hash, writer.Version
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("deployment key upgrade unavailable")
	}
	return row, nil
}
