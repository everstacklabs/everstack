package projects

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/jmoiron/sqlx"
)

// RegisterProductGuard protects the ON DELETE CASCADE even while native
// placement is switched off. Explicit detach and move check their own exact
// placement. Whole-project removal must satisfy every affected product.
func RegisterProductGuard(s *Store) {
	s.Guards.Removal(55, "product_present", s.checkProjectProducts)
}

func (s *Store) protectsProducts() bool {
	return slices.ContainsFunc(s.Guards.removals, func(g removalGuard) bool {
		return g.order == 55 && g.code == "product_present"
	})
}

func (s *Store) checkProjectProducts(ctx context.Context, tx *sqlx.Tx, c RemovalCheck) (*Conflict, error) {
	if !c.WholeProject {
		return nil, nil
	}
	var rows []struct {
		Kind, ID, Environment string
	}
	err := tx.SelectContext(ctx, &rows, `SELECT p.kind,p.resource_id::text AS id,e.kind AS environment
 FROM hosting_product_placements p JOIN hosting_environments e
 ON (e.tenant_id,e.project_id,e.id)=(p.tenant_id,p.project_id,p.environment_id)
 WHERE p.tenant_id=$1 AND p.project_id=$2 AND p.kind<>'bucket'
 ORDER BY p.kind,p.resource_id FOR UPDATE OF p`, c.Tenant, c.Project)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	for _, row := range rows {
		if row.Environment != "production" || !s.Products.Enabled(c.Tenant, row.Kind) {
			return &Conflict{Message: "This project has placements that cannot be removed right now."}, nil
		}
	}
	u, err := s.Products.user(ctx, c.Tenant)
	if err != nil {
		return nil, err
	}
	if !u.production || !u.has("sandboxes.delete") || !u.has("sandboxes.read") {
		return nil, ErrForbidden
	}
	for _, row := range rows {
		if !u.has(row.Kind+"s.read") || !u.has(row.Kind+"s.write") {
			return nil, ErrForbidden
		}
	}
	return nil, nil
}

// CheckNativeWriteTx orders native admission with grouping changes. The
// caller supplies the actual row identity, never IDs from the request, and
// owns a READ COMMITTED transaction. Keep this shared lock through admission.
// A replacement with the same ID does not inherit an older placement.
func (p *Products) CheckNativeWriteTx(ctx context.Context, tx *sqlx.Tx, instance, kind, id string, created time.Time, action string) error {
	if !p.Enabled(instance, kind) {
		return nil
	}
	if tx == nil || !productUUID(id) || created.IsZero() || (action != "write" && action != "delete") {
		return errAccessUnavailable
	}
	if err := NewLocks(tx, instance).Grouping(ctx, false); err != nil {
		return err
	}
	// This must be a separate statement after the advisory lock wait.
	var placed bool
	var isolation string
	err := tx.QueryRowContext(ctx, `SELECT current_setting('transaction_isolation'),EXISTS (
 SELECT 1 FROM hosting_product_placements p
 JOIN hosting_environments e ON (e.tenant_id,e.project_id,e.id)=(p.tenant_id,p.project_id,p.environment_id)
 WHERE p.tenant_id=$1 AND p.kind=$2 AND p.resource_id=$3 AND p.resource_created_at=$4 AND e.kind='production')`,
		instance, kind, id, created).Scan(&isolation, &placed)
	if err != nil || isolation != "read committed" {
		return errAccessUnavailable
	}
	if !placed {
		return nil
	}
	u, err := p.user(ctx, instance)
	if errors.Is(err, ErrNotFound) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if !u.production || !u.has(kind+"s."+action) {
		return ErrForbidden
	}
	return nil
}

// CheckNativeWrite is for writers serialized independently of the project
// transaction, e.g. Sites under its cross-replica slug lock. Release the
// grouping lock before any native object or edge operation.
func (p *Products) CheckNativeWrite(ctx context.Context, instance, kind, id string, created time.Time, action string) error {
	if !p.Enabled(instance, kind) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := p.config.Projects.DB.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted, ReadOnly: true})
	if err != nil {
		return errAccessUnavailable
	}
	defer tx.Rollback()
	if err = database.SetTenantGUC(ctx, tx, instance); err != nil {
		return errAccessUnavailable
	}
	return p.CheckNativeWriteTx(ctx, tx, instance, kind, id, created, action)
}
