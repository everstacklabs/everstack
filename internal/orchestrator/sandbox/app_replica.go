package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// AppReplica identifies the assignment observed by an app controller. The
// same sandbox ID can be reused, released or assigned to an agent while the
// controller is waiting for capacity.
type AppReplica struct {
	ID, Incarnation, Tenant, Release, Lease string
}

func (r *Repository) ScaleAppReplica(ctx context.Context, peer AppReplica, desired string, limit int, scope sandbox.TenantScope) error {
	previous := StateRunning
	switch desired {
	case DesireRunning:
		previous = StateSleeping
		if limit != sandbox.UnlimitedSandboxLimit && limit <= 0 {
			return sandbox.ErrConcurrentSandboxLimit
		}
	case DesireSleeping:
	default:
		return fmt.Errorf("invalid replica state %q", desired)
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if desired == DesireRunning && limit != sandbox.UnlimitedSandboxLimit {
		if err := lockReviveSlot(ctx, tx, peer.ID, limit, scope); err != nil {
			return err
		}
	}
	// Recheck the lease, origin, ownership and requested state under lock. A
	// stale autoscaler must not undo an explicit stop or wake a detached guest.
	var id string
	err = tx.GetContext(ctx, &id, `SELECT s.id FROM sandbox_instances s
 JOIN sandbox_app_targets t ON t.sandbox_id=s.id AND t.incarnation=s.workspace_incarnation
 JOIN sandbox_apps a ON a.active_release=t.release_id
 JOIN sandbox_instances origin ON origin.id=a.sandbox_id AND origin.workspace_incarnation=a.incarnation
 WHERE s.id=$1 AND s.workspace_incarnation=$2 AND a.tenant_id=$3
 AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=a.tenant_id
 AND COALESCE(NULLIF(origin.instance_id,''),origin.tenant_id)=a.tenant_id
 AND t.release_id=$4 AND t.position>0 AND a.lease=$5 AND a.lease_until>now() AND a.published
 AND origin.desired_state='running' AND origin.destroyed_at IS NULL
 AND COALESCE(origin.config->>'network_mode','') IN ('','allow','whitelist')
 AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')
 AND s.agent_id IS NULL AND NOT s.persistent AND s.destroyed_at IS NULL
 AND s.lifecycle_state=$6 AND s.desired_state=$6
 FOR UPDATE OF a,t,s,origin`, peer.ID, peer.Incarnation, peer.Tenant, peer.Release, peer.Lease, previous)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, setDesiredStateQuery, id, desired, "app_policy"); err != nil {
		return err
	}
	return tx.Commit()
}
