package projects

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

var ErrVolume = errors.New("Production apps can't use volumes yet. Unmount the volume first.")

// SANDBOX_MOUNTS_JSON is untrusted text, not necessarily valid JSON. Parse
// it like the guest without depending on PostgreSQL 16's IS JSON predicate.
// Only fetch candidate machines. Never include the config in an error.
const volumeMounts = `WITH candidates AS (
 SELECT s.id,
   EXISTS (SELECT 1 FROM sandbox_volume_mounts m WHERE m.sandbox_id=s.id AND m.tenant_id=$1
    AND (m.volume_id=ANY($3::text[]) OR ''=ANY($3::text[]))) AS linked,
   COALESCE(s.config->>'storage_mounts','') AS mounts,
   COALESCE(s.config#>>'{env_vars,SANDBOX_MOUNTS_JSON}','') AS raw
 FROM sandbox_instances s WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
  AND s.destroyed_at IS NULL AND s.lifecycle_state<>'terminated'
  AND ($2::text[] IS NULL OR s.id=ANY($2::text[]))
)
SELECT id,linked,COALESCE((SELECT bucket_name FROM tenant_volume_buckets WHERE tenant_id=$1),''),
 CASE WHEN octet_length(mounts)<=1048576 THEN mounts END,
 CASE WHEN octet_length(raw)<=1048576 THEN raw END
FROM candidates WHERE linked OR mounts NOT IN ('','[]','null') OR raw NOT IN ('','[]','null')
LIMIT 1001`

type mountQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func volumeUsers(ctx context.Context, db mountQueryer, tenant string, pool, volumes []string) ([]string, error) {
	rows, err := db.QueryContext(ctx, volumeMounts, tenant, pq.Array(pool), pq.Array(volumes))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var users []string
	all := slices.Contains(volumes, "")
	for n := 0; rows.Next(); n++ {
		var id, bucket string
		var linked bool
		var mounts, raw sql.NullString
		if err := rows.Scan(&id, &linked, &bucket, &mounts, &raw); err != nil {
			return nil, err
		}
		if n >= 1000 || !mounts.Valid || !raw.Valid {
			return nil, errAccessUnavailable
		}
		for _, config := range []string{mounts.String, raw.String} {
			for _, v := range sandbox.ManagedMountIDs(tenant, bucket, config) {
				if all || v == "" || slices.Contains(volumes, v) {
					linked = true
					break
				}
			}
		}
		if linked {
			users = append(users, id)
		}
	}
	return users, rows.Err()
}

// Placement and purge try the same per-machine advisory locks. In particular
// a concurrent detach cannot hide a purge, and slow object storage does not
// hold machine rows or block unrelated grouping changes.
func fencePurge(ctx context.Context, tx *sqlx.Tx, tenant string, ids []string) error {
	var acquired bool
	if err := tx.GetContext(ctx, &acquired, `SELECT bool_and(pg_try_advisory_xact_lock(
  hashtextextended('hosting-purge/'||$1||'/'||id,0))) FROM unnest($2::text[]) AS u(id)`, tenant, pq.Array(ids)); err != nil {
		return err
	}
	if !acquired {
		return ErrBusy
	}
	return nil
}

func checkProductionVolumes(ctx context.Context, tx *sqlx.Tx, tenant string, pool []string) error {
	if err := fencePurge(ctx, tx, tenant, pool); err != nil {
		return err
	}
	ids, err := volumeUsers(ctx, tx, tenant, pool, []string{""})
	if err != nil {
		return err
	}
	// Revisit once the provisioner can issue per-volume credentials.
	if len(ids) > 0 {
		return ErrVolume
	}
	return nil
}

// A purge takes the exclusive volume lock even before a first mount. A
// bucket-wide or ambiguous mount must conflict with every purge in its own
// tenant. Use a separate shared key for that case so unrelated purges can run.
const mountFence = `SELECT bool_and(CASE WHEN id='' THEN
 pg_try_advisory_xact_lock(hashtextextended('hosting-bucket/'||$1,0))
 ELSE pg_try_advisory_xact_lock_shared(hashtextextended('hosting-volume/'||$1||'/'||id,0)) END)
 FROM unnest($2::text[]) AS v(id)`

const purgeFence = `SELECT pg_try_advisory_xact_lock_shared(hashtextextended('hosting-bucket/'||$1,0))
 AND pg_try_advisory_xact_lock(hashtextextended('hosting-volume/'||$1||'/'||$2,0))`

// Check both the destination and any legacy production users of the volume.
// Repeat on the transaction that persists the mount, under the grouping lock.
func (s *Store) CheckVolumeMounts(ctx context.Context, tx *sql.Tx, tenant, target string, ids []string) error {
	if s.For(tenant) == nil || len(ids) == 0 {
		return nil
	}
	if s.DB == nil || !validID(target) {
		return errAccessUnavailable
	}
	var db mountQueryer = s.DB
	if tx != nil {
		if _, err := tx.ExecContext(ctx, lockDeployment, tenant); err != nil {
			return errAccessUnavailable
		}
		if _, err := tx.ExecContext(ctx, `SELECT id FROM sandbox_instances WHERE
 COALESCE(NULLIF(instance_id,''),tenant_id)=$1 AND id=$2 FOR UPDATE`, tenant, target); err != nil {
			return errAccessUnavailable
		}
		db = tx
	}
	var allowed bool
	if err := db.QueryRowContext(ctx, mountFence, tenant, pq.Array(ids)).Scan(&allowed); err != nil || !allowed {
		return errAccessUnavailable
	}
	err := s.CheckMachinesTx(DenyProductionWrite(ctx), tx, tenant, []string{target}, false)
	if err == nil {
		var users []string
		users, err = volumeUsers(ctx, db, tenant, nil, ids)
		if err == nil && len(users) > 0 {
			err = s.CheckMachinesTx(ctx, tx, tenant, users, false)
		}
	}
	if err != nil && !errors.Is(err, ErrForbidden) {
		return errAccessUnavailable
	}
	return err
}

func (s *Store) LockVolumeDelete(ctx context.Context, tenant, id string) (func(), error) {
	if s.For(tenant) == nil {
		return func() {}, nil
	}
	if s.DB == nil {
		return nil, errAccessUnavailable
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, errAccessUnavailable
	}
	release := func() { _ = tx.Rollback() }
	var allowed bool
	if err := tx.GetContext(ctx, &allowed, purgeFence, tenant, id); err != nil || !allowed {
		release()
		return nil, errAccessUnavailable
	}
	machines, err := volumeUsers(ctx, tx, tenant, nil, []string{id})
	if err == nil && len(machines) > 0 {
		if err = fencePurge(ctx, tx, tenant, machines); err == nil {
			err = s.CheckMachinesTx(ctx, tx.Tx, tenant, machines, true)
		}
	}
	if err != nil {
		release()
		if errors.Is(err, ErrForbidden) {
			return nil, err
		}
		return nil, errAccessUnavailable
	}
	return release, nil
}
