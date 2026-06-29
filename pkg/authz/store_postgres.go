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

// Write implements TupleStore. Idempotent via ON CONFLICT DO NOTHING. Every row
// is stamped with the ctx tenant; a missing tenant fails closed.
func (s *PostgresStore) Write(ctx context.Context, tuples ...Tuple) error {
	if len(tuples) == 0 {
		return nil
	}
	tenant := TenantFromContext(ctx)
	if tenant == "" {
		return fmt.Errorf("authz: refusing to write tuples without a tenant in context")
	}
	q := fmt.Sprintf(`INSERT INTO %s
		(tenant_id, object_type, object_id, relation, subject_type, subject_id, subject_relation)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT DO NOTHING`, s.table)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, t := range tuples {
		if _, err := tx.ExecContext(ctx, q,
			tenant, t.Object.Type, t.Object.ID, t.Relation,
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
	tenant := TenantFromContext(ctx)
	if tenant == "" {
		return fmt.Errorf("authz: refusing to delete tuples without a tenant in context")
	}
	q := fmt.Sprintf(`DELETE FROM %s WHERE
		tenant_id=$1 AND object_type=$2 AND object_id=$3 AND relation=$4 AND
		subject_type=$5 AND subject_id=$6 AND subject_relation=$7`, s.table)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, t := range tuples {
		if _, err := tx.ExecContext(ctx, q,
			tenant, t.Object.Type, t.Object.ID, t.Relation,
			t.Subject.Object.Type, t.Subject.Object.ID, t.Subject.Relation,
		); err != nil {
			return fmt.Errorf("authz: delete tuple %s: %w", t, err)
		}
	}
	return tx.Commit()
}

// DeleteObject implements TupleStore: removes every tuple where object is the
// object, tenant-scoped, fail-closed without a tenant.
func (s *PostgresStore) DeleteObject(ctx context.Context, object Object) error {
	tenant := TenantFromContext(ctx)
	if tenant == "" {
		return fmt.Errorf("authz: refusing to delete object without a tenant in context")
	}
	q := fmt.Sprintf(`DELETE FROM %s WHERE tenant_id=$1 AND object_type=$2 AND object_id=$3`, s.table)
	if _, err := s.db.ExecContext(ctx, q, tenant, object.Type, object.ID); err != nil {
		return fmt.Errorf("authz: delete object %s: %w", object, err)
	}
	return nil
}

// ListSubjects implements TupleStore. Scoped to the ctx tenant; fails closed
// without one so a check can never read across tenants.
func (s *PostgresStore) ListSubjects(ctx context.Context, object Object, relation string) ([]Subject, error) {
	tenant := TenantFromContext(ctx)
	if tenant == "" {
		return nil, fmt.Errorf("authz: refusing to read tuples without a tenant in context")
	}
	q := fmt.Sprintf(`SELECT subject_type, subject_id, subject_relation
		FROM %s WHERE tenant_id=$1 AND object_type=$2 AND object_id=$3 AND relation=$4`, s.table)
	rows, err := s.db.QueryxContext(ctx, q, tenant, object.Type, object.ID, relation)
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
