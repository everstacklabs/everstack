package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	runtimesandbox "github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/recovery"
	"github.com/lib/pq"
)

var ErrForkIdempotencyConflict = errors.New("idempotency key already used for another request")

type ForkOperation struct {
	ID            string `db:"id"`
	ChildID       string `db:"child_sandbox_id"`
	RequestSHA256 string `db:"request_sha256"`
	State         string `db:"state"`
	Kind          string `db:"kind"`
}

const forkSelect = `SELECT o.id, COALESCE(o.child_sandbox_id,'') AS child_sandbox_id, o.request_sha256,o.kind,
 CASE WHEN o.state='queued' THEN COALESCE(si.lifecycle_state, 'terminated') ELSE o.state END AS state
 FROM sandbox_checkpoint_operations o LEFT JOIN sandbox_instances si
 ON si.id=o.child_sandbox_id AND si.tenant_id=o.tenant_id
 WHERE o.tenant_id=$1 AND o.instance_id=$2 AND o.idempotency_key=$3`

func (r *Repository) GetFork(ctx context.Context, tenantID, instanceID, key string) (*ForkOperation, error) {
	return r.getProvisioningOperation(ctx, tenantID, instanceID, key, "filesystem_fork")
}

func (r *Repository) GetRestore(ctx context.Context, tenantID, instanceID, key string) (*ForkOperation, error) {
	return r.getProvisioningOperation(ctx, tenantID, instanceID, key, "restore")
}

func (r *Repository) getProvisioningOperation(ctx context.Context, tenantID, instanceID, key, kind string) (*ForkOperation, error) {
	var op ForkOperation
	err := r.db.GetContext(ctx, &op, forkSelect, tenantID, instanceID, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil && op.Kind != kind {
		return nil, ErrForkIdempotencyConflict
	}
	return &op, err
}

type ForkAdmission struct {
	OperationID, InstanceID, IdempotencyKey, RequestSHA256 string
	SourceID, SourceIncarnation, SourceRunID               string
	ReservedBytes                                          int64
	CheckpointID                                           string
	WorkLimit                                              int64
}

// InsertFork reserves the child compute slot and journals the request in the
// same transaction, under the same organization lock as ordinary creation.
func (r *Repository) InsertFork(ctx context.Context, row Row, a ForkAdmission, limit int, scope runtimesandbox.TenantScope) (*ForkOperation, error) {
	if row.TenantID == "" || a.IdempotencyKey == "" || a.OperationID == "" || a.SourceRunID == "" || a.SourceIncarnation == "" || a.ReservedBytes < 0 {
		return nil, errors.New("invalid fork admission")
	}
	kind := "filesystem_fork"
	if a.CheckpointID != "" {
		kind = "restore"
	}
	scope = scopeIncluding(scope, row.TenantID)
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, scope.LockName()); err != nil {
		return nil, err
	}
	var existing ForkOperation
	err = tx.GetContext(ctx, &existing, forkSelect, row.TenantID, a.InstanceID, a.IdempotencyKey)
	if err == nil {
		if existing.Kind != kind {
			return nil, ErrForkIdempotencyConflict
		}
		if existing.RequestSHA256 != a.RequestSHA256 {
			return nil, ErrForkIdempotencyConflict
		}
		return &existing, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var sourceID string
	if kind == "restore" {
		err = tx.GetContext(ctx, &sourceID, `SELECT source_sandbox_id FROM sandbox_checkpoints WHERE id=$1 AND tenant_id=$2 AND instance_id=$3 AND source_sandbox_id=$4 AND source_incarnation=$5 AND source_run_id=$6 AND deleted_at IS NULL AND expires_at>NOW() FOR UPDATE`, a.CheckpointID, row.TenantID, a.InstanceID, a.SourceID, a.SourceIncarnation, a.SourceRunID)
	} else {
		err = tx.GetContext(ctx, &sourceID, `SELECT id FROM sandbox_instances WHERE id=$1 AND tenant_id=$2 AND (COALESCE(instance_id,'')=$3 OR (COALESCE(instance_id,'')='' AND tenant_id=$3)) AND workspace_incarnation=$4 AND workspace_run_id=$5 AND lifecycle_state='running' AND destroyed_at IS NULL FOR UPDATE`, a.SourceID, row.TenantID, a.InstanceID, a.SourceIncarnation, a.SourceRunID)
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, recovery.ErrNotFound
		}
		return nil, fmt.Errorf("fork source changed or is unavailable: %w", err)
	}
	if kind == "restore" {
		if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "sandbox-recovery:"+scope.Key); err != nil {
			return nil, err
		}
		var used int64
		err = tx.GetContext(ctx, &used, `SELECT
 (SELECT COALESCE(SUM(quantity),0) FROM sandbox_recovery_usage WHERE tenant_id=ANY($1::text[]) AND meter IN ('materialized_bytes','restored_bytes') AND occurred_at>=date_trunc('month',NOW()))+
 (SELECT COALESCE(SUM(reserved_bytes),0) FROM sandbox_checkpoint_operations WHERE tenant_id=ANY($1::text[]) AND kind='restore' AND state='queued')`, scope.AliasArray())
		if err != nil {
			return nil, err
		}
		if a.WorkLimit <= 0 || a.ReservedBytes > a.WorkLimit-used {
			return nil, recovery.ErrBudget
		}
	}
	if limit != runtimesandbox.UnlimitedSandboxLimit {
		var used int
		err = tx.GetContext(ctx, &used, `SELECT COUNT(*) FROM sandbox_instances WHERE tenant_id=ANY($1::text[])
 AND (lifecycle_state IN ('pending','creating','provisioning','running','stopping','reviving','terminating')
 OR (billing_started_at IS NOT NULL AND billing_ended_at IS NULL))`, scope.AliasArray())
		if err != nil {
			return nil, err
		}
		if limit <= 0 || used >= limit {
			return nil, runtimesandbox.ErrConcurrentSandboxLimit
		}
	}
	code, err := GenerateShortCode()
	if err != nil {
		return nil, err
	}
	var id string
	err = tx.QueryRowxContext(ctx, insertPendingQuery, row.ID, row.SessionID, row.TenantID, row.Backend, row.Image,
		StatePending, row.Config, StatePending, DesireRunning, row.Name, false, code, []byte("{}"), 7, -1, 15, 10080, nil).Scan(&id)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE sandbox_instances SET instance_id=NULLIF($2,'') WHERE id=$1`, id, a.InstanceID); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_checkpoint_operations
 (id,tenant_id,instance_id,idempotency_key,request_sha256,kind,source_sandbox_id,source_incarnation,source_run_id,child_sandbox_id,reserved_bytes,checkpoint_id)
 VALUES ($1,$2,$3,$4,$5,$11,$6,$7,$8,$9,$10,NULLIF($12,''))`, a.OperationID, row.TenantID, a.InstanceID, a.IdempotencyKey, a.RequestSHA256, a.SourceID, a.SourceIncarnation, a.SourceRunID, id, a.ReservedBytes, kind, a.CheckpointID)
	if err != nil {
		var constraint *pq.Error
		if errors.As(err, &constraint) && constraint.Code == "23505" {
			return nil, ErrForkIdempotencyConflict
		}
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &ForkOperation{ID: a.OperationID, ChildID: id, RequestSHA256: a.RequestSHA256, State: StatePending}, nil
}
