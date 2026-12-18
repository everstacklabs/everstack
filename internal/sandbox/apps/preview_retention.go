package apps

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

const previewRetentionBatch = 128

type previewCursor struct {
	Tenant  string `db:"tenant_id"`
	Release string `db:"release_id"`
}

// RunPreviewRetention is independent of the pool and publishing flags. Turning
// off captures must not strand previously stored pictures after a policy change.
// Resolve must read the actual policy: a fail-closed read decision alone does
// not distinguish an enabled policy from an unavailable policy service.
func RunPreviewRetention(ctx context.Context, db *sqlx.DB, resolve func(context.Context) (bool, error)) {
	if db == nil || resolve == nil {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var after previewCursor
	for {
		if after == (previewCursor{}) {
			pruneReplacedPreviews(ctx, db)
		}
		after = sweepPreviewRetention(ctx, db, resolve, after)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Storing a picture already prunes its predecessors. This covers a replacement
// that never got one: every attempt failed, it is a worker, or captures are off.
func pruneReplacedPreviews(ctx context.Context, db *sqlx.DB) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, _ = db.ExecContext(ctx, `DELETE FROM sandbox_app_previews WHERE release_id IN (
 SELECT p.release_id FROM sandbox_app_previews p WHERE p.screenshot IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM sandbox_apps a WHERE a.tenant_id=p.tenant_id AND a.sandbox_id=p.sandbox_id
     AND a.incarnation=p.incarnation AND p.release_id IN (a.active_release,a.port_release))
 LIMIT $1)`, previewRetentionBatch)
}

func sweepPreviewRetention(ctx context.Context, db *sqlx.DB, resolve func(context.Context) (bool, error), after previewCursor) previewCursor {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var pictures []previewCursor
	if err := db.SelectContext(ctx, &pictures, `SELECT tenant_id,release_id FROM sandbox_app_previews
 WHERE screenshot IS NOT NULL AND (tenant_id,release_id)>($1,$2)
 ORDER BY tenant_id,release_id LIMIT $3`, after.Tenant, after.Release, previewRetentionBatch); err != nil {
		return after
	}
	if len(pictures) == 0 {
		return previewCursor{}
	}
	// No connection or row lock is held across policy reads. Advance even
	// past an unavailable tenant so it cannot starve later tenants.
	for len(pictures) > 0 && ctx.Err() == nil {
		tenant := pictures[0].Tenant
		var releases []string
		for len(pictures) > 0 && pictures[0].Tenant == tenant {
			after = pictures[0]
			releases = append(releases, after.Release)
			pictures = pictures[1:]
		}
		policyCtx, stop := context.WithTimeout(contextkeys.WithTenantID(ctx, tenant), time.Second)
		enabled, err := resolve(policyCtx)
		confirmed := err == nil && policyCtx.Err() == nil && enabled
		stop()
		if confirmed {
			// Match only pictures from this batch. A failed delete is
			// retried on the next pass, and reads still check the policy.
			_, _ = db.ExecContext(ctx, `DELETE FROM sandbox_app_previews WHERE tenant_id=$1
 AND release_id=ANY($2) AND screenshot IS NOT NULL`, tenant, pq.Array(releases))
		}
	}
	return after
}
