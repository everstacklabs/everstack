package projects

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// The dashboard supplies the original private cell only after a fresh
// membership and custody check. Internal map-only callers have no opt-in.
func (s *Store) checkBucketView(ctx context.Context, tenant, cell string) error {
	if s.For(tenant) == nil || !validID(cell) || !s.Guards.ProtectsBuckets() {
		return ErrNotFound
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok || !contextkeys.IsDashboardUser(ctx) || contextkeys.AgentHop(ctx) != 0 || sandbox.IsAgentSandbox(ctx) {
		return ErrForbidden
	}
	d, ok = d.AwaitVerified(ctx, tenant)
	if !ok || !d.Perms.Has("sandboxes.read") || !d.Perms.Has("storage.read") || retention.Enabled(ctx) {
		return ErrForbidden
	}
	return nil
}

// CheckBucketView exposes checkBucketView to scoped reads. cell must be the
// server-supplied cell from the bucket dashboard's grant, never a client value.
func (s *Store) CheckBucketView(ctx context.Context, tenant, cell string) error {
	return s.checkBucketView(ctx, tenant, cell)
}

// A product is visible only in the original placement, environment, cell
// and incarnation. This filter runs before both the map and directory caps.
// $5 is a server-supplied cell ID, never a client filter, and may be empty.
// $6 are the native kinds this caller may read. A native placement stays
// visible after its target is gone, so the map can offer to detach it.
const visibleDefinitions = `
 SELECT c.* FROM (` + componentDefinitions + `) c
 LEFT JOIN hosting_buckets b ON c.kind='bucket' AND b.tenant_id=c.tenant_id AND b.project_id=c.project_id
  AND b.environment_id=c.environment_id AND b.id=c.resource_id AND b.created_at=c.resource_created_at AND b.cell_id=$5
 WHERE c.environment_id IS NULL OR b.id IS NOT NULL OR (c.kind<>'bucket' AND c.kind=ANY($6::text[]))`

// A historical label must not disclose an inaccessible current target.
// After removal, retain only events for a tombstoned component of this
// exact project and environment. Filter before the overview's LIMIT.
const visibleBucketActivity = `(x.resource_kind='bucket'
 AND x.action IN ('resource_added','resource_removed')
 AND x.sandbox_id IS NULL AND x.service_id IS NULL AND x.release_id IS NULL AND x.variable_name IS NULL
 AND (EXISTS (
   SELECT 1 FROM hosting_product_placements p
   JOIN hosting_buckets b ON b.tenant_id=p.tenant_id AND b.project_id=p.project_id
    AND b.environment_id=p.environment_id AND b.id=p.resource_id AND b.created_at=p.resource_created_at
   WHERE p.tenant_id=x.tenant_id AND p.project_id=x.project_id AND p.environment_id=x.environment_id
    AND p.kind='bucket' AND p.component_id=x.component_id AND p.placement_id=x.placement_id
    AND p.placed_at<=x.occurred_at AND b.cell_id=$5)
 OR EXISTS (
   SELECT 1 FROM hosting_bucket_creates c
   WHERE c.tenant_id=x.tenant_id AND c.project_id=x.project_id AND c.environment_id=x.environment_id
    AND c.component_id=x.component_id AND c.deleted_at IS NOT NULL AND c.created_at<=x.occurred_at)))`

type BucketUsage struct {
	Bytes           int64     `db:"bytes" json:"bytes"`
	Objects         int64     `db:"objects" json:"objects"`
	ReservedBytes   int64     `db:"reserved_bytes" json:"reserved_bytes"`
	ReservedObjects int64     `db:"reserved_objects" json:"reserved_objects"`
	PendingBytes    int64     `db:"pending_bytes" json:"pending_removal_bytes"`
	PendingObjects  int64     `db:"pending_objects" json:"pending_removal_objects"`
	ObservedAt      time.Time `db:"observed_at" json:"observed_at"`
}

// Fetch counters only for the bounded visible page, in the same snapshot
// as its placements. A pending delete is still charged, but no longer live.
func loadBucketUsage(ctx context.Context, tx *sqlx.Tx, tenant, cell string, env *Environment) error {
	byID := make(map[string]*Component)
	ids := make([]string, 0)
	for i := range env.Components {
		c := &env.Components[i]
		if c.Kind == "bucket" {
			byID[c.BucketID] = c
			ids = append(ids, c.BucketID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []struct {
		BucketUsage
		ID, State string
	}
	err := tx.SelectContext(ctx, &rows, `SELECT b.id::text,b.state,b.reserved_bytes,b.reserved_objects,
 b.bytes-x.pending_bytes AS bytes,b.objects-x.pending_objects AS objects,
 x.pending_bytes,x.pending_objects,transaction_timestamp() AS observed_at
 FROM hosting_buckets b
 CROSS JOIN LATERAL (
  SELECT COALESCE(sum(size_bytes),0)::bigint AS pending_bytes,count(*) AS pending_objects
  FROM hosting_bucket_objects o WHERE o.tenant_id=b.tenant_id AND o.project_id=b.project_id
   AND o.environment_id=b.environment_id AND o.bucket_id=b.id AND o.state='deleting'
 ) x
 WHERE b.tenant_id=$1 AND b.project_id=$2 AND b.environment_id=$3 AND b.cell_id=$4 AND b.id=ANY($5::uuid[])`,
		tenant, env.Project.ID, env.ID, cell, pq.Array(ids))
	if err != nil {
		return err
	}
	if len(rows) != len(ids) {
		return errAccessUnavailable
	}
	for i := range rows {
		r := &rows[i]
		c := byID[r.ID]
		if c == nil || r.Bytes < 0 || r.Objects < 0 {
			return errAccessUnavailable
		}
		c.State, c.Usage = r.State, &r.BucketUsage
	}
	return nil
}
