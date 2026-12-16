package projects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
)

// Some mounts have an explicit link. The create path persists the rewritten
// object-store mount instead, including credentials that must stay in SQL.
// Sleeping machines still own their mounts. A bucket root covers every volume.
const volumeMounts = `WITH live AS MATERIALIZED (
 SELECT s.id,left(COALESCE(NULLIF(s.name,''),s.id),255) AS name,
  CASE WHEN jsonb_typeof(s.config->'storage_mounts')='array' THEN s.config->'storage_mounts' ELSE '[]'::jsonb END ||
  CASE WHEN (s.config#>>'{env_vars,SANDBOX_MOUNTS_JSON}') IS JSON ARRAY
   THEN (s.config#>>'{env_vars,SANDBOX_MOUNTS_JSON}')::jsonb ELSE '[]'::jsonb END AS mounts
 FROM sandbox_instances s WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
  AND s.destroyed_at IS NULL AND s.lifecycle_state<>'terminated'
), stored AS (
 SELECT s.id,lower(m->>'type') AS kind,m->>'bucket' AS bucket,trim(both '/' FROM COALESCE(m->>'subpath','')) AS prefix
 FROM live s CROSS JOIN LATERAL jsonb_array_elements(s.mounts) raw(item)
 CROSS JOIN LATERAL (
   -- Go decodes mount keys case-insensitively. JSONB loses the order of
   -- duplicate spellings, so treat ambiguous mounts as a whole bucket.
   SELECT CASE WHEN count(*)<>count(DISTINCT lower(key))
    THEN jsonb_build_object('type','r2','bucket',$2::text)
    ELSE jsonb_object_agg(lower(key),value) END AS m
   FROM jsonb_each(CASE WHEN jsonb_typeof(item)='object' THEN item ELSE '{}'::jsonb END)
   WHERE lower(key) IN ('type','bucket','subpath')
 ) normalized
), mounts(sandbox_id,volume_id) AS (
 SELECT s.id,m.volume_id FROM live s JOIN sandbox_volume_mounts m ON m.sandbox_id=s.id AND m.tenant_id=$1
 UNION ALL SELECT id,bucket FROM stored WHERE kind='everstack-volume' AND bucket<>''
 UNION ALL SELECT id,split_part(prefix,'/',2) FROM stored
  WHERE kind IN ('s3','r2') AND (bucket=$2 OR bucket IN
   (SELECT bucket_name FROM tenant_volume_buckets WHERE tenant_id=$1))
   AND (prefix='' OR split_part(prefix,'/',1)='volumes')
)`

type SharedVolumeError struct{ Sandbox string }

func (e *SharedVolumeError) Error() string {
	return fmt.Sprintf("A volume is also mounted by sandbox %q. Unmount it there first.", e.Sandbox)
}

func checkSharedVolumes(ctx context.Context, tx *sqlx.Tx, tenant string, pool []string) error {
	var other string
	err := tx.GetContext(ctx, &other, volumeMounts+`
 SELECT s.name FROM mounts outside JOIN live s ON s.id=outside.sandbox_id
 WHERE outside.sandbox_id<>ALL($3::text[]) AND EXISTS (
  SELECT 1 FROM mounts inside WHERE inside.sandbox_id=ANY($3::text[])
   AND (inside.volume_id=outside.volume_id OR inside.volume_id='' OR outside.volume_id=''))
 ORDER BY s.id LIMIT 1`, tenant, volstore.BucketName(tenant), pq.Array(pool))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &SharedVolumeError{Sandbox: loghistory.RedactJobText(other)}
}

const volumeTargets = volumeMounts + `
 SELECT sandbox_id FROM mounts WHERE volume_id=ANY($3::text[]) OR volume_id='' OR ''=ANY($3::text[])`

// Run admission before provisioning credentials. Recheck under the shared
// grouping lock on the transaction that persists the new machine's mounts.
func (s *Store) CheckVolumeMounts(ctx context.Context, tx *sql.Tx, tenant string, ids []string) error {
	if s == nil || len(ids) == 0 {
		return nil
	}
	if tx != nil {
		if _, err := tx.ExecContext(ctx, lockDeployment, tenant); err != nil {
			return errAccessUnavailable
		}
	}
	err := s.checkTargetsTx(ctx, tx, tenant, false, volumeTargets, volstore.BucketName(tenant), pq.Array(ids))
	if err != nil && !errors.Is(err, ErrForbidden) {
		return errAccessUnavailable
	}
	return err
}

// A purge may involve many calls to storage. Fence only machines using the
// volume against placement, never all projects in the instance.
func (s *Store) LockVolumeDelete(ctx context.Context, tenant, id string) (func(), error) {
	if s.DB == nil {
		return nil, errAccessUnavailable
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, errAccessUnavailable
	}
	release := func() { _ = tx.Rollback() }
	var machines []string
	err = tx.SelectContext(ctx, &machines, `SELECT s.id FROM sandbox_instances s
 WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.id IN (`+volumeTargets+`)
 ORDER BY s.id LIMIT 1001 FOR KEY SHARE OF s`, tenant, volstore.BucketName(tenant), pq.Array([]string{id}))
	if err != nil || len(machines) > 1000 {
		release()
		return nil, errAccessUnavailable
	}
	if len(machines) == 0 {
		release()
		return func() {}, nil
	}
	if err = s.CheckMachinesTx(ctx, tx.Tx, tenant, machines, true); err != nil {
		release()
		if errors.Is(err, ErrForbidden) {
			return nil, err
		}
		return nil, errAccessUnavailable
	}
	return release, nil
}
