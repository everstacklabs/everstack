package sandbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// destroyDirectCompute is for cleanup outside a claimed lifecycle transition.
// Inventory, recovered routes and shutdown can all lack the manager-only
// billing fields. Read the allocation before destruction, then settle that
// exact run. An empty destroy reason keeps the row for repo reprovisioning.
func (m *SandboxManager) destroyDirectCompute(ctx context.Context, inst *Instance, usageReason, destroyReason string) error {
	if inst == nil {
		return nil
	}
	sample := *inst
	var runID string
	if m.db != nil {
		var start sql.NullTime
		var owner, container string
		err := m.db.QueryRowContext(ctx, `
			SELECT tenant_id, COALESCE(container_id,''), workspace_run_id, billing_started_at
			FROM sandbox_instances WHERE id=$1`, inst.ID).Scan(&owner, &container, &runID, &start)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			// A backend-only orphan has no durable charge to invent or finalize.
			sample.BillingStartedAt = time.Time{}
		case err != nil:
			return fmt.Errorf("read sandbox allocation before cleanup: %w", err)
		default:
			if (sample.Config.TenantID != "" && sample.Config.TenantID != owner) ||
				(sample.ContainerID != "" && container != "" && sample.ContainerID != container) ||
				(!sample.BillingStartedAt.IsZero() && start.Valid && sample.BillingStartedAt.UnixMicro() != start.Time.UnixMicro()) {
				return fmt.Errorf("%w: sandbox allocation changed before cleanup", ErrLifecycleTransitionRejected)
			}
			sample.Config.TenantID = owner
			sample.BillingStartedAt = nullTimeValue(start)
		}
	}
	if !sample.BillingStartedAt.IsZero() {
		m.captureNetworkBytes(ctx, &sample)
	}
	err := m.destroyBackendAndConfirmGone(ctx, sample.ID)
	if err == nil && !sample.BillingStartedAt.IsZero() && !m.recordUsageForInstance(ctx, &sample, EventDestroyed, usageReason, time.Now().UTC()) {
		err = ErrComputeSettlementPending
	}
	if runID != "" && (destroyReason != "" || errors.Is(err, ErrComputeSettlementPending)) {
		if destroyReason == "" {
			destroyReason = "system"
		}
		if finishErr := m.finishDirectCleanup(sample.ID, runID, err, destroyReason); finishErr != nil {
			return errors.Join(err, finishErr)
		}
	}
	return err
}

// Only the captured run may be released. A failed destroy or settlement
// remains claimable by the configured lifecycle worker, including the
// legacy reaper. No cleanup marker may discard a billing window.
func (m *SandboxManager) finishDirectCleanup(id, runID string, destroyErr error, reason string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var errText *string
	if destroyErr != nil {
		s := destroyErr.Error()
		errText = &s
	}
	res, err := m.db.ExecContext(ctx, `
		UPDATE sandbox_instances
		SET status=CASE WHEN $1 THEN 'stopped' ELSE 'terminating' END,
		    destroyed_at=CASE WHEN $1 THEN NOW() ELSE destroyed_at END,
		    error=$2,destroy_reason=$3,desired_state='terminated',
		    lifecycle_state=CASE WHEN $1 THEN 'terminated' ELSE 'terminating' END,
		    reconcile_after=CASE WHEN $1 THEN NOW()+INTERVAL '24 hours' ELSE NOW() END,
		    reconcile_locked_by=NULL,reconcile_locked_at=NULL,updated_at=NOW()
		WHERE id=$4 AND workspace_run_id=$5 AND (NOT $1 OR billing_started_at IS NULL)`,
		destroyErr == nil, errText, reason, id, runID)
	if err != nil {
		return fmt.Errorf("record sandbox cleanup: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("%w: sandbox changed during cleanup", ErrLifecycleTransitionRejected)
	}
	return nil
}
