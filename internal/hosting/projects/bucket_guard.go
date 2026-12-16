package projects

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/jmoiron/sqlx"
)

// RegisterBucketGuard must be called even on a gateway with admissions
// disabled. No grouping edit may remove a bucket or its closing fence.
func RegisterBucketGuard(g *Guards) {
	g.Removal(50, "bucket_present", func(ctx context.Context, tx *sqlx.Tx, c RemovalCheck) (*Conflict, error) {
		var present bool
		err := tx.GetContext(ctx, &present, `SELECT EXISTS (
 SELECT 1 FROM hosting_product_placements
 WHERE tenant_id=$1 AND project_id=$2 AND kind='bucket'
 AND ($3 OR (environment_id=$4 AND component_id=$5)))`,
			c.Tenant, c.Project, c.WholeProject, c.Environment, c.Component)
		if err != nil || !present {
			return nil, err
		}
		return &Conflict{Message: "Remove the file storage bucket in its settings first."}, nil
	})
}

// ProtectsBuckets is checked when assembling the dashboard. Do not admit
// creations on a project store missing the corresponding teardown guard.
func (g *Guards) ProtectsBuckets() bool {
	return slices.ContainsFunc(g.removals, func(r removalGuard) bool {
		return r.order == 50 && r.code == "bucket_present"
	})
}

// A bucket has no hosting_components row. Resolve the exact parent chain
// before invoking the ordered removal guards. Even a missing guard can never
// turn a generic detach into a bucket removal or a successful no-op.
func (s *Store) checkBucketDetach(ctx context.Context, tx *sqlx.Tx, c RemovalCheck, in Removal) error {
	var found string
	err := tx.GetContext(ctx, &found, `SELECT p.component_id
 FROM hosting_product_placements p
 JOIN hosting_environments e ON e.tenant_id=p.tenant_id AND e.project_id=p.project_id
 AND e.id=p.environment_id AND e.kind='production'
 JOIN hosting_buckets b ON b.tenant_id=p.tenant_id AND b.project_id=p.project_id
 AND b.environment_id=p.environment_id AND b.id=p.resource_id AND b.created_at=p.resource_created_at
 WHERE p.tenant_id=$1 AND p.project_id=$2 AND p.environment_id=$3 AND p.component_id=$4
 AND p.kind='bucket' FOR UPDATE OF p`, c.Tenant, c.Project, c.Environment, c.Component)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return storeError(err)
	}
	if err := s.checkRemoval(ctx, tx, in, c); err != nil {
		return storeError(err)
	}
	return ErrNotFound
}
