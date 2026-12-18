package apps

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
)

// Commit the boot identity before the first write. Even if a runner reply is
// lost or the gateway exits during the transfer, the next worker can clean up
// without following a sandbox ID to its new tenant or boot.
func rememberUnit(ctx context.Context, tx *sqlx.Tx, j job, m machine, run string, t sandbox.ReleaseTarget) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO sandbox_app_runtime_units AS u
 (tenant_id,app_label,release_id,sandbox_id,incarnation,workspace_run_id,backend_tenant,owner_run_id,lease)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
 ON CONFLICT (release_id,sandbox_id,owner_run_id) DO UPDATE SET lease=EXCLUDED.lease,workspace_run_id=EXCLUDED.workspace_run_id
 WHERE u.tenant_id=EXCLUDED.tenant_id AND u.backend_tenant=EXCLUDED.backend_tenant AND u.app_label=EXCLUDED.app_label
 AND u.incarnation=EXCLUDED.incarnation AND NOT u.cleanup`,
		j.Tenant, j.Label, j.Key, m.ID, m.Incarnation, run, t.TenantID, t.OwnerRunID, j.Lease)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrChanged
	}
	return nil
}

// Failures during startup can arrive after a deadline. Fence the request by
// job lease. Never stop a serving release, including on an ambiguous commit.
func (s *Service) cancelUnit(parent context.Context, j job, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 14*time.Second)
	defer cancel()
	_, err := s.DB.ExecContext(ctx, `UPDATE sandbox_app_runtime_units u SET cleanup=true,next_check=now()
 WHERE tenant_id=$1 AND release_id=$2 AND sandbox_id=$3 AND lease=$4
 AND NOT EXISTS (SELECT 1 FROM sandbox_apps a JOIN sandbox_app_targets t ON t.release_id=a.active_release
 WHERE a.label=u.app_label AND a.tenant_id=u.tenant_id AND a.published AND a.active_release=u.release_id
 AND t.sandbox_id=u.sandbox_id AND t.incarnation=u.incarnation AND t.wanted AND t.run_id=u.workspace_run_id)`,
		j.Tenant, j.Key, id, j.Lease)
	if err == nil {
		s.reapUnits(ctx, j.Label, j.Key)
	}
}

func (s *Service) runUnitCleanup(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.reapUnits(ctx, "", "")
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// A failed release, removed app, sleeping replica or explicit cancellation
// no longer owns its unit. The cleanup record outlives the release history.
// Concurrent gateways skip rows already being cleaned by another worker.
func (s *Service) reapUnits(ctx context.Context, label, release string) {
	if !s.VariablesEnabled() && !s.WorkersEnabled() {
		return
	}
	for i := 0; i < 16 && ctx.Err() == nil; i++ {
		progress, err := s.reapOneUnit(ctx, label, release)
		if err != nil || !progress {
			return
		}
	}
}

func (s *Service) reapOneUnit(parent context.Context, label, release string) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, 13*time.Second)
	defer cancel()
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var t sandbox.ReleaseTarget
	var sameBoot bool
	err = tx.QueryRowContext(ctx, `SELECT u.sandbox_id,u.backend_tenant,u.owner_run_id,u.release_id,
 s.id IS NOT NULL AS same_boot
 FROM sandbox_app_runtime_units u
 LEFT JOIN sandbox_instances s ON s.id=u.sandbox_id AND s.workspace_incarnation=u.incarnation
 AND s.tenant_id=u.backend_tenant AND s.config->>'owner_run_id'=u.owner_run_id AND s.destroyed_at IS NULL
 WHERE ($1::text='' OR u.app_label=$1) AND ($2::text='' OR u.release_id=$2)
 AND ($3::text='' OR u.tenant_id=$3) AND u.next_check<=now()
 AND (u.cleanup OR s.id IS NULL OR NOT EXISTS (
   SELECT 1 FROM sandbox_apps a WHERE a.label=u.app_label AND a.tenant_id=u.tenant_id AND
   (a.pending_release=u.release_id OR (a.published AND a.active_release=u.release_id AND EXISTS (
     SELECT 1 FROM sandbox_app_targets t WHERE t.release_id=u.release_id AND t.sandbox_id=u.sandbox_id
       AND t.incarnation=u.incarnation AND t.wanted)))))
 ORDER BY u.next_check LIMIT 1 FOR UPDATE OF u SKIP LOCKED`, label, release, s.CanaryTenant).Scan(&t.SandboxID, &t.TenantID, &t.OwnerRunID, &t.ReleaseID, &sameBoot)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if sameBoot && s.Transport.InstallReleaseEnvironment(ctx, t, nil) != nil {
		_, err = tx.ExecContext(ctx, `UPDATE sandbox_app_runtime_units SET cleanup=true,next_check=clock_timestamp()+interval '15 seconds'
 WHERE release_id=$1 AND sandbox_id=$2 AND owner_run_id=$3`, t.ReleaseID, t.SandboxID, t.OwnerRunID)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM sandbox_app_runtime_units
 WHERE release_id=$1 AND sandbox_id=$2 AND owner_run_id=$3`, t.ReleaseID, t.SandboxID, t.OwnerRunID)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
