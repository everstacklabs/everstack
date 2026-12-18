package appservices

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"
)

// Run is safe on every gateway. A driver call holds the service's row lock
// through its bounded operation. Retire, restore and other reconcilers cannot
// race it. A crash leaves the same desired state for the next idempotent pass.
func (m *Manager) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		for i := 0; i < max(m.Limit, m.PoolLimit); i++ {
			work, err := m.reconcile(ctx)
			if err != nil && ctx.Err() == nil {
				// Neither Kubernetes response bodies nor DB statements are safe here.
				slog.Warn("app services: database reconciliation unavailable")
			}
			if err != nil || !work {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) reconcile(parent context.Context) (bool, error) {
	if !m.Configured() {
		return false, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	tx, err := m.DB.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var tenant, id, kind, sealed, volumeUID string
	var retired, expired bool
	err = tx.QueryRowContext(ctx, `SELECT tenant_id,id,kind,credential,volume_uid,purge_after IS NOT NULL,COALESCE(purge_after<=now(),false)
 FROM sandbox_app_services WHERE (tenant_id=$1 OR $2) AND next_check<=now()
 ORDER BY next_check,id LIMIT 1 FOR UPDATE SKIP LOCKED`, m.Tenant, m.AllInstances).Scan(&tenant, &id, &kind, &sealed, &volumeUID, &retired, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	opCtx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	status := "provisioning"
	interval := 3
	// Every operation, including cleanup after a suspension, uses the owner
	// of the locked row and its tenant-bound credential.
	r, err := m.open(tenant, id, kind, sealed)
	r.VolumeUID = volumeUID
	var done bool
	if err == nil {
		switch {
		case expired:
			status = "purging"
			done, err = m.Driver.Delete(opCtx, r)
			if done && err == nil {
				if _, err = tx.ExecContext(ctx, `DELETE FROM sandbox_app_services WHERE tenant_id=$1 AND id=$2 AND purge_after<=now()`, tenant, id); err != nil {
					return false, err
				}
				return true, tx.Commit()
			}
		case retired:
			status = "retiring"
			done, err = m.Driver.Suspend(opCtx, r)
			if done {
				status = "retained"
				interval = 300
			}
		default:
			var allowed bool
			allowed, err = m.CheckAccess(opCtx, tenant)
			if err == nil {
				if allowed && volumeUID == "" {
					var uid string
					uid, err = m.Driver.Prepare(opCtx, r)
					if err == nil && uid == "" {
						err = ErrVolumeLost
					}
					if err == nil {
						volumeUID = uid
						interval = 0
					}
				} else if allowed {
					done, err = m.Driver.Ensure(opCtx, r)
					if done {
						status = "ready"
						interval = 20
					}
				} else {
					status = "suspending"
					done, err = m.Driver.Suspend(opCtx, r)
					if done {
						status = "suspended"
						interval = 30
					}
				}
			}
		}
	}
	if err != nil {
		status = "error"
		interval = 15
		if errors.Is(err, ErrVolumeLost) {
			status = "storage_error"
			interval = 60
		}
		slog.Warn("app services: database operation will retry", "service_id", id, "kind", kind)
	}
	_, err = tx.ExecContext(ctx, `UPDATE sandbox_app_services SET status=$3,volume_uid=$5,
 updated_at=CASE WHEN status<>$3 THEN now() ELSE updated_at END,
 next_check=LEAST(CASE WHEN purge_after>now() THEN purge_after END,clock_timestamp()+$4*interval '1 second')
 WHERE tenant_id=$1 AND id=$2`, tenant, id, status, interval, volumeUID)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
