package recovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	"github.com/lib/pq"
)

type Checkpoint struct {
	ID           string          `db:"id" json:"id"`
	SourceID     string          `db:"source_sandbox_id" json:"source_sandbox_id"`
	Manifest     json.RawMessage `db:"manifest" json:"-"`
	SourceConfig json.RawMessage `db:"source_config" json:"-"`
	CreatedAt    time.Time       `db:"created_at" json:"created_at"`
	ExpiresAt    time.Time       `db:"expires_at" json:"expires_at"`
}

func (r *Repository) List(ctx context.Context, s Scope, sourceID string) ([]Checkpoint, error) {
	items := []Checkpoint{}
	err := r.db.SelectContext(ctx, &items, `SELECT id,source_sandbox_id,manifest,source_config,created_at,expires_at FROM sandbox_checkpoints WHERE tenant_id=$1 AND instance_id=$2 AND deleted_at IS NULL AND expires_at>NOW() AND ($3='' OR source_sandbox_id=$3) ORDER BY created_at DESC LIMIT 1000`, s.TenantID, s.InstanceID, sourceID)
	return items, err
}

func (r *Repository) Get(ctx context.Context, s Scope, id string) (*Checkpoint, error) {
	var item Checkpoint
	err := r.db.GetContext(ctx, &item, `SELECT id,source_sandbox_id,manifest,source_config,created_at,expires_at FROM sandbox_checkpoints WHERE tenant_id=$1 AND instance_id=$2 AND id=$3 AND deleted_at IS NULL AND expires_at>NOW()`, s.TenantID, s.InstanceID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &item, err
}

func (r *Repository) Delete(ctx context.Context, s Scope, id string) error {
	result, err := r.db.ExecContext(ctx, `UPDATE sandbox_checkpoints SET deleted_at=COALESCE(deleted_at,NOW()) WHERE tenant_id=$1 AND instance_id=$2 AND id=$3`, s.TenantID, s.InstanceID, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Collect expires manifests first, then releases their references. Chunk rows
// are locked across the remote delete so a new claim cannot race with GC.
func (r *Repository) Collect(ctx context.Context, store *snapshot.ObjectStoreBacked) error {
	type victim struct {
		ID       string `db:"id"`
		TenantID string `db:"tenant_id"`
	}
	// Serialize tombstoning with restore admission, which locks the same row.
	for n := 0; n < 100; n++ {
		tx, err := r.db.BeginTxx(ctx, nil)
		if err != nil {
			return err
		}
		var v victim
		err = tx.GetContext(ctx, &v, `SELECT c.id,c.tenant_id FROM sandbox_checkpoints c
   WHERE (c.deleted_at IS NOT NULL OR c.expires_at<=NOW()) AND c.objects_deleted_at IS NULL
   AND NOT EXISTS(SELECT 1 FROM sandbox_checkpoint_operations o JOIN sandbox_instances si ON si.id=o.child_sandbox_id AND si.tenant_id=o.tenant_id
    WHERE o.checkpoint_id=c.id AND o.tenant_id=c.tenant_id AND o.kind='restore' AND si.lifecycle_state IN ('pending','creating','reviving'))
   ORDER BY c.id FOR UPDATE OF c SKIP LOCKED LIMIT 1`)
		if errors.Is(err, sql.ErrNoRows) {
			tx.Rollback()
			break
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = store.DeleteFilesystemCheckpointManifest(ctx, v.TenantID, v.ID); err != nil {
			tx.Rollback()
			return err
		}
		// Lock chunk rows before changing ref counts, as capture publication does.
		var hashes []string
		err = tx.SelectContext(ctx, &hashes, `SELECT c.sha256 FROM sandbox_checkpoint_chunks c JOIN sandbox_checkpoint_chunk_refs ref USING(tenant_id,sha256) WHERE ref.checkpoint_id=$1 AND ref.tenant_id=$2 ORDER BY c.sha256 FOR UPDATE OF c`, v.ID, v.TenantID)
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM sandbox_checkpoint_chunk_refs WHERE tenant_id=$1 AND checkpoint_id=$2`, v.TenantID, v.ID)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `WITH closed AS (
   UPDATE sandbox_checkpoint_chunks c SET retained_since=NULL WHERE tenant_id=$1 AND sha256=ANY($2::text[]) AND retained_since IS NOT NULL
   AND NOT EXISTS(SELECT 1 FROM sandbox_checkpoint_chunk_refs ref WHERE ref.tenant_id=c.tenant_id AND ref.sha256=c.sha256)
   RETURNING c.tenant_id,c.sha256,c.stored_bytes)
   INSERT INTO sandbox_recovery_storage_intervals(tenant_id,sha256,stored_bytes,started_at,ended_at)
   SELECT c.tenant_id,c.sha256,c.stored_bytes,original.retained_since,NOW() FROM closed c JOIN sandbox_checkpoint_chunks original USING(tenant_id,sha256)`, v.TenantID, pq.Array(hashes))
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE sandbox_checkpoints SET deleted_at=COALESCE(deleted_at,NOW()),objects_deleted_at=NOW() WHERE id=$1`, v.ID)
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	// Failed jobs can publish a manifest immediately before losing their lease.
	// Wait beyond the bounded runner/upload deadline before reclaiming it.
	var abandoned []victim
	if err := r.db.SelectContext(ctx, &abandoned, `SELECT id,tenant_id FROM sandbox_checkpoint_operations WHERE kind='capture' AND state='failed' AND updated_at<NOW()-INTERVAL '10 minutes' AND objects_deleted_at IS NULL LIMIT 100`); err != nil {
		return err
	}
	for _, v := range abandoned {
		if err := store.DeleteFilesystemCheckpointManifest(ctx, v.TenantID, v.ID); err != nil {
			return err
		}
		if _, err := r.db.ExecContext(ctx, `UPDATE sandbox_checkpoint_operations SET objects_deleted_at=NOW() WHERE id=$1 AND state='failed'`, v.ID); err != nil {
			return err
		}
	}
	for n := 0; n < 100; n++ {
		tx, err := r.db.BeginTxx(ctx, nil)
		if err != nil {
			return err
		}
		var c struct {
			TenantID string `db:"tenant_id"`
			SHA256   string `db:"sha256"`
		}
		err = tx.GetContext(ctx, &c, `SELECT c.tenant_id,c.sha256 FROM sandbox_checkpoint_chunks c
 WHERE NOT EXISTS(SELECT 1 FROM sandbox_checkpoint_chunk_refs r WHERE r.tenant_id=c.tenant_id AND r.sha256=c.sha256)
 AND NOT EXISTS(SELECT 1 FROM sandbox_checkpoint_chunk_claims cl JOIN sandbox_checkpoint_operations o ON o.id=cl.operation_id
 WHERE cl.tenant_id=c.tenant_id AND cl.sha256=c.sha256 AND (o.state IN ('queued','capturing') OR (o.state='failed' AND o.updated_at>NOW()-INTERVAL '10 minutes')))
 ORDER BY c.created_at FOR UPDATE OF c SKIP LOCKED LIMIT 1`)
		if errors.Is(err, sql.ErrNoRows) {
			tx.Rollback()
			return nil
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = store.DeleteFilesystemCheckpointChunk(ctx, c.TenantID, c.SHA256); err != nil {
			tx.Rollback()
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM sandbox_checkpoint_chunk_claims WHERE tenant_id=$1 AND sha256=$2`, c.TenantID, c.SHA256)
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM sandbox_checkpoint_chunks WHERE tenant_id=$1 AND sha256=$2`, c.TenantID, c.SHA256)
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
