package authz

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
)

// PostgresStore is a TupleStore backed by the relation_tuples table. It targets
// the cloud control-plane DB (everstack schema) where the org/workspace/
// instance graph lives; a self-hosted instance can point it at its own schema.
type PostgresStore struct {
	db    *sqlx.DB
	table string // qualified or unqualified table name (default "relation_tuples")
}

// NewPostgresStore builds a Postgres-backed tuple store. table defaults to
// "relation_tuples" (resolved via the connection's search_path) when empty.
func NewPostgresStore(db *sqlx.DB, table string) *PostgresStore {
	if table == "" {
		table = "relation_tuples"
	}
	return &PostgresStore{db: db, table: table}
}

// Write implements TupleStore. Idempotent via ON CONFLICT DO NOTHING.
func (s *PostgresStore) Write(ctx context.Context, tuples ...Tuple) error {
	if len(tuples) == 0 {
		return nil
	}
	q := fmt.Sprintf(`INSERT INTO %s
		(object_type, object_id, relation, subject_type, subject_id, subject_relation)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT DO NOTHING`, s.table)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, t := range tuples {
		if _, err := tx.ExecContext(ctx, q,
			t.Object.Type, t.Object.ID, t.Relation,
			t.Subject.Object.Type, t.Subject.Object.ID, t.Subject.Relation,
		); err != nil {
			return fmt.Errorf("authz: write tuple %s: %w", t, err)
		}
	}
	return tx.Commit()
}

// Delete implements TupleStore.
func (s *PostgresStore) Delete(ctx context.Context, tuples ...Tuple) error {
	if len(tuples) == 0 {
		return nil
	}
	q := fmt.Sprintf(`DELETE FROM %s WHERE
		object_type=$1 AND object_id=$2 AND relation=$3 AND
		subject_type=$4 AND subject_id=$5 AND subject_relation=$6`, s.table)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, t := range tuples {
		if _, err := tx.ExecContext(ctx, q,
			t.Object.Type, t.Object.ID, t.Relation,
			t.Subject.Object.Type, t.Subject.Object.ID, t.Subject.Relation,
		); err != nil {
			return fmt.Errorf("authz: delete tuple %s: %w", t, err)
		}
	}
	return tx.Commit()
}

// ListSubjects implements TupleStore.
func (s *PostgresStore) ListSubjects(ctx context.Context, object Object, relation string) ([]Subject, error) {
	q := fmt.Sprintf(`SELECT subject_type, subject_id, subject_relation
		FROM %s WHERE object_type=$1 AND object_id=$2 AND relation=$3`, s.table)
	rows, err := s.db.QueryxContext(ctx, q, object.Type, object.ID, relation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subject
	for rows.Next() {
		var st, sid, srel string
		if err := rows.Scan(&st, &sid, &srel); err != nil {
			return nil, err
		}
		out = append(out, Subject{Object: Object{Type: st, ID: sid}, Relation: srel})
	}
	return out, rows.Err()
}

// compile-time interface check
var _ TupleStore = (*PostgresStore)(nil)
