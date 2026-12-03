package recovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

var ErrBudget = errors.New("recovery budget exhausted")
var ErrLeaseLost = errors.New("recovery operation lease lost")
var ErrConflict = errors.New("idempotency key already used for another request")
var ErrNotFound = errors.New("recovery point not found")

type Scope struct {
	TenantID, InstanceID, OrganizationID string
	Aliases                              []string
}
type Operation struct {
	CheckpointID     sql.NullString  `db:"checkpoint_id" json:"-"`
	ChildID          sql.NullString  `db:"child_sandbox_id" json:"-"`
	ID               string          `db:"id" json:"id"`
	Kind             string          `db:"kind" json:"kind"`
	TenantID         string          `db:"tenant_id" json:"-"`
	InstanceID       string          `db:"instance_id" json:"-"`
	SourceID         string          `db:"source_sandbox_id" json:"source_sandbox_id"`
	Incarnation      string          `db:"source_incarnation" json:"-"`
	RunID            string          `db:"source_run_id" json:"-"`
	BackendRunID     string          `db:"source_backend_run_id" json:"-"`
	State            string          `db:"state" json:"state"`
	Epoch            int64           `db:"fencing_epoch" json:"-"`
	LeaseOwner       sql.NullString  `db:"lease_owner" json:"-"`
	ReservedBytes    int64           `db:"reserved_bytes" json:"reserved_bytes"`
	MaxScanBytes     int64           `db:"max_scan_bytes" json:"-"`
	ScannedBytes     int64           `db:"scanned_bytes" json:"-"`
	Attempts         int             `db:"attempts" json:"-"`
	RetentionSeconds int64           `db:"retention_seconds" json:"retention_seconds"`
	RequestSHA256    string          `db:"request_sha256" json:"-"`
	Details          json.RawMessage `db:"details" json:"-"`
	ErrorCode        string          `db:"error_code" json:"error_code,omitempty"`
}

const opColumns = `checkpoint_id,child_sandbox_id,id,kind,tenant_id,instance_id,source_sandbox_id,source_incarnation,source_run_id,source_backend_run_id,state,fencing_epoch,lease_owner,reserved_bytes,max_scan_bytes,scanned_bytes,attempts,retention_seconds,request_sha256,details,error_code`

type Repository struct{ db *sqlx.DB }

func NewRepository(db *sqlx.DB) *Repository { return &Repository{db: db} }

func (r *Repository) HasCaptureRequest(ctx context.Context, s Scope, key, sourceID string) (bool, error) {
	var found bool
	err := r.db.GetContext(ctx, &found, `SELECT EXISTS(SELECT 1 FROM sandbox_checkpoint_operations WHERE tenant_id=$1 AND instance_id=$2 AND idempotency_key=$3 AND source_sandbox_id=$4 AND kind='capture')`, s.TenantID, s.InstanceID, key, sourceID)
	return found, err
}

func (r *Repository) GetOperation(ctx context.Context, s Scope, id string) (*Operation, error) {
	var op Operation
	err := r.db.GetContext(ctx, &op, `SELECT `+opColumns+` FROM sandbox_checkpoint_operations WHERE id=$1 AND tenant_id=$2 AND instance_id=$3`, id, s.TenantID, s.InstanceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err == nil && op.ChildID.Valid && op.State == "queued" {
		// Project provisioning progress until its durable result commits. Later
		// sleep/deletion must not rewrite a successfully completed operation.
		err = r.db.GetContext(ctx, &op.State, `SELECT lifecycle_state FROM sandbox_instances WHERE id=$1 AND tenant_id=$2`, op.ChildID.String, s.TenantID)
		if errors.Is(err, sql.ErrNoRows) {
			op.State = "terminated"
			err = nil
		}
	}
	return &op, err
}

type CaptureAdmission struct {
	Scope                                                                     Scope
	IdempotencyKey, RequestSHA256, SourceID, Incarnation, RunID, BackendRunID string
	SourceConfig                                                              json.RawMessage
	ScanBytes                                                                 int64
	Retention                                                                 time.Duration
	Allowance                                                                 Allowance
	Policy                                                                    BackupPolicy
}

func (r *Repository) ReplayCapture(ctx context.Context, s Scope, key, digest string) (*Operation, error) {
	var op Operation
	err := r.db.GetContext(ctx, &op, `SELECT `+opColumns+` FROM sandbox_checkpoint_operations WHERE tenant_id=$1 AND instance_id=$2 AND idempotency_key=$3`, s.TenantID, s.InstanceID, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if op.Kind != "capture" || op.RequestSHA256 != digest {
		return nil, ErrConflict
	}
	return &op, nil
}

// AdmitCapture reserves stored bytes and scan work at organization scope. The
// authoritative source incarnation is checked under a row lock in this same
// transaction, before any capture can touch a runner or object storage.
func (r *Repository) AdmitCapture(ctx context.Context, a CaptureAdmission) (*Operation, error) {
	if a.Scope.TenantID == "" || a.Scope.OrganizationID == "" || a.IdempotencyKey == "" || len(a.IdempotencyKey) > 128 || len(a.RequestSHA256) != 64 || a.BackendRunID == "" || a.ScanBytes <= 0 || a.Retention <= 0 || a.Retention > a.Allowance.Retention {
		return nil, errors.New("invalid capture admission")
	}
	aliases := append([]string{a.Scope.TenantID}, a.Scope.Aliases...)
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "sandbox-recovery:"+a.Scope.OrganizationID); err != nil {
		return nil, err
	}
	var old Operation
	err = tx.GetContext(ctx, &old, `SELECT `+opColumns+` FROM sandbox_checkpoint_operations WHERE tenant_id=$1 AND instance_id=$2 AND idempotency_key=$3`, a.Scope.TenantID, a.Scope.InstanceID, a.IdempotencyKey)
	if err == nil {
		if old.Kind != "capture" || old.RequestSHA256 != a.RequestSHA256 {
			return nil, ErrConflict
		}
		return &old, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var source string
	err = tx.GetContext(ctx, &source, `SELECT id FROM sandbox_instances WHERE id=$1 AND tenant_id=$2
 AND (COALESCE(instance_id,'')=$3 OR (COALESCE(instance_id,'')='' AND tenant_id=$3))
 AND workspace_incarnation=$4 AND workspace_run_id=$5 AND lifecycle_state='running' AND destroyed_at IS NULL FOR UPDATE`, a.SourceID, a.Scope.TenantID, a.Scope.InstanceID, a.Incarnation, a.RunID)
	if err != nil {
		return nil, ErrNotFound
	}
	var usage struct {
		Active, Today, Points int
		Reserved, Scanned     int64
	}
	err = tx.GetContext(ctx, &usage, `SELECT
 COUNT(*) FILTER (WHERE state IN ('queued','capturing')) AS active,
 COUNT(*) FILTER (WHERE created_at>=date_trunc('day',NOW())) AS today,
 COALESCE(SUM(reserved_bytes) FILTER (WHERE state IN ('queued','capturing')),0) AS reserved,
 COALESCE(SUM(scanned_bytes+CASE WHEN state IN ('queued','capturing') THEN max_scan_bytes ELSE 0 END) FILTER (WHERE created_at>=date_trunc('month',NOW())),0) AS scanned,
 COUNT(*) FILTER (WHERE state IN ('queued','capturing')) AS points
 FROM sandbox_checkpoint_operations WHERE tenant_id=ANY($1::text[]) AND kind='capture'`, pq.Array(aliases))
	if err != nil {
		return nil, err
	}
	var points int
	if err = tx.GetContext(ctx, &points, `SELECT count(*) FROM sandbox_checkpoints WHERE tenant_id=ANY($1::text[]) AND deleted_at IS NULL AND expires_at>NOW()`, pq.Array(aliases)); err != nil {
		return nil, err
	}
	var stored int64
	err = tx.GetContext(ctx, &stored, `SELECT COALESCE(SUM(stored_bytes),0) FROM sandbox_checkpoint_chunks c WHERE c.tenant_id=ANY($1::text[]) AND EXISTS(SELECT 1 FROM sandbox_checkpoint_chunk_refs r WHERE r.tenant_id=c.tenant_id AND r.sha256=c.sha256)`, pq.Array(aliases))
	if err != nil {
		return nil, err
	}
	available := a.Allowance.RetainedBytes - stored - usage.Reserved
	if a.Policy.Enabled {
		var local struct {
			Points                    int
			Stored, Scanned, Reserved int64
		}
		err = tx.GetContext(ctx, &local, `SELECT
 (SELECT COUNT(*) FROM sandbox_checkpoints WHERE tenant_id=$1 AND source_sandbox_id=$2 AND deleted_at IS NULL AND expires_at>NOW())+(SELECT COUNT(*) FROM sandbox_checkpoint_operations WHERE tenant_id=$1 AND source_sandbox_id=$2 AND kind='capture' AND state IN ('queued','capturing')) AS points,
 (SELECT COALESCE(SUM(c.stored_bytes),0) FROM sandbox_checkpoint_chunks c WHERE c.tenant_id=$1 AND EXISTS(SELECT 1 FROM sandbox_checkpoint_chunk_refs ref JOIN sandbox_checkpoints cp ON cp.id=ref.checkpoint_id AND cp.tenant_id=ref.tenant_id WHERE ref.tenant_id=c.tenant_id AND ref.sha256=c.sha256 AND cp.source_sandbox_id=$2)) AS stored,
 (SELECT COALESCE(SUM(scanned_bytes+CASE WHEN state IN ('queued','capturing') THEN max_scan_bytes ELSE 0 END),0) FROM sandbox_checkpoint_operations WHERE tenant_id=$1 AND source_sandbox_id=$2 AND kind='capture' AND created_at>=date_trunc('month',NOW())) AS scanned,
 (SELECT COALESCE(SUM(reserved_bytes),0) FROM sandbox_checkpoint_operations WHERE tenant_id=$1 AND source_sandbox_id=$2 AND kind='capture' AND state IN ('queued','capturing')) AS reserved`, a.Scope.TenantID, a.SourceID)
		if err != nil {
			return nil, err
		}
		if local.Points >= a.Policy.MaxRecoveryPoints || a.ScanBytes > a.Policy.MaxWorkBytes-local.Scanned {
			return nil, ErrBudget
		}
		available = min(available, a.Policy.MaxStoredBytes-local.Stored-local.Reserved)
	}
	if usage.Active >= a.Allowance.Concurrency || usage.Today >= a.Allowance.CapturesPerDay || points+usage.Points >= a.Allowance.RecoveryPoints || a.ScanBytes > a.Allowance.ScanBytes-usage.Scanned || available < 0 {
		return nil, ErrBudget
	}
	opID := uuid.NewString()
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_checkpoint_operations
 (id,tenant_id,instance_id,idempotency_key,request_sha256,kind,source_sandbox_id,source_incarnation,source_run_id,source_backend_run_id,reserved_bytes,max_scan_bytes,retention_seconds,details,work_byte_limit,organization_key,accounting_tenants)
 VALUES($1,$2,$3,$4,$5,'capture',$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, opID, a.Scope.TenantID, a.Scope.InstanceID, a.IdempotencyKey, a.RequestSHA256, a.SourceID, a.Incarnation, a.RunID, a.BackendRunID, min(available, a.ScanBytes), a.ScanBytes, int64(a.Retention/time.Second), a.SourceConfig, a.Allowance.WorkBytes, a.Scope.OrganizationID, pq.Array(aliases))
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetOperation(ctx, a.Scope, opID)
}

func (r *Repository) Claim(ctx context.Context, worker string) (*Operation, error) {
	var op Operation
	err := r.db.GetContext(ctx, &op, `UPDATE sandbox_checkpoint_operations SET state='capturing',fencing_epoch=fencing_epoch+1,lease_owner=$1,lease_expires_at=NOW()+INTERVAL '5 minutes',attempts=attempts+1,updated_at=NOW()
 WHERE id=(SELECT id FROM sandbox_checkpoint_operations WHERE kind='capture' AND next_attempt_at<=NOW()
 AND (state='queued' OR (state='capturing' AND lease_expires_at<NOW())) ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1)
 RETURNING `+opColumns, worker)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &op, err
}

func (r *Repository) ValidateSource(ctx context.Context, op *Operation) error {
	var id string
	err := r.db.GetContext(ctx, &id, `SELECT id FROM sandbox_instances WHERE id=$1 AND tenant_id=$2 AND (COALESCE(instance_id,'')=$3 OR (COALESCE(instance_id,'')='' AND tenant_id=$3)) AND workspace_incarnation=$4 AND workspace_run_id=$5 AND lifecycle_state='running' AND destroyed_at IS NULL`, op.SourceID, op.TenantID, op.InstanceID, op.Incarnation, op.RunID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func checkLease(ctx context.Context, tx *sqlx.Tx, op *Operation) error {
	var id string
	err := tx.GetContext(ctx, &id, `SELECT id FROM sandbox_checkpoint_operations WHERE id=$1 AND tenant_id=$2 AND state='capturing' AND fencing_epoch=$3 AND lease_owner=$4 AND lease_expires_at>NOW() FOR UPDATE`, op.ID, op.TenantID, op.Epoch, op.LeaseOwner.String)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrLeaseLost
	}
	return err
}

func (r *Repository) ClaimChunk(ctx context.Context, op *Operation, c snapshot.CheckpointChunk) (bool, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := checkLease(ctx, tx, op); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_checkpoint_chunks(tenant_id,sha256,encoded_sha256,logical_bytes,stored_bytes,created_by) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, op.TenantID, c.SHA256, c.EncodedSHA256, c.LogicalBytes, c.StoredBytes, op.ID)
	if err != nil {
		return false, err
	}
	var sum string
	err = tx.GetContext(ctx, &sum, `SELECT encoded_sha256 FROM sandbox_checkpoint_chunks WHERE tenant_id=$1 AND sha256=$2 AND stored_bytes=$3 AND logical_bytes=$4 FOR UPDATE`, op.TenantID, c.SHA256, c.StoredBytes, c.LogicalBytes)
	if err != nil {
		return false, err
	}
	if sum != c.EncodedSHA256 {
		return false, errors.New("checkpoint chunk metadata changed")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_checkpoint_chunk_claims(operation_id,tenant_id,sha256) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, op.ID, op.TenantID, c.SHA256)
	if err != nil {
		return false, err
	}
	var used int64
	if err := tx.GetContext(ctx, &used, `SELECT COALESCE(SUM(c.stored_bytes),0) FROM sandbox_checkpoint_chunks c JOIN sandbox_checkpoint_chunk_claims cl USING(tenant_id,sha256) WHERE cl.operation_id=$1 AND NOT EXISTS(SELECT 1 FROM sandbox_checkpoint_chunk_refs r WHERE r.tenant_id=c.tenant_id AND r.sha256=c.sha256)`, op.ID); err != nil {
		return false, err
	}
	if used > op.ReservedBytes {
		return false, ErrBudget
	}
	var referenced bool
	if err := tx.GetContext(ctx, &referenced, `SELECT EXISTS(SELECT 1 FROM sandbox_checkpoint_chunk_refs WHERE tenant_id=$1 AND sha256=$2)`, op.TenantID, c.SHA256); err != nil {
		return false, err
	}
	return !referenced, tx.Commit()
}

func (r *Repository) Complete(ctx context.Context, op *Operation, m *snapshot.FilesystemCheckpoint) error {
	if m == nil || m.ID != op.ID || m.Owner.TenantID != op.TenantID || m.Owner.SandboxID != op.SourceID || m.Owner.Incarnation != op.Incarnation || m.Owner.RunID != op.RunID || m.LogicalBytes > op.MaxScanBytes {
		return errors.New("checkpoint does not match reserved operation")
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkLease(ctx, tx, op); err != nil {
		return err
	}
	// Settle successful materialization under the same organization lock as
	// restore admission. Scan reservations are separate from customer work.
	var budget struct {
		Limit        int64          `db:"work_byte_limit"`
		Organization string         `db:"organization_key"`
		Aliases      pq.StringArray `db:"accounting_tenants"`
	}
	if err = tx.GetContext(ctx, &budget, `SELECT work_byte_limit,organization_key,accounting_tenants FROM sandbox_checkpoint_operations WHERE id=$1`, op.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "sandbox-recovery:"+budget.Organization); err != nil {
		return err
	}
	var used int64
	if err = tx.GetContext(ctx, &used, `SELECT
  (SELECT COALESCE(SUM(quantity),0) FROM sandbox_recovery_usage WHERE tenant_id=ANY($1::text[]) AND meter IN ('materialized_bytes','restored_bytes') AND occurred_at>=date_trunc('month',NOW()))+
  (SELECT COALESCE(SUM(reserved_bytes),0) FROM sandbox_checkpoint_operations WHERE tenant_id=ANY($1::text[]) AND kind='restore' AND state='queued')+
  (SELECT COALESCE(SUM(c.logical_bytes),0) FROM sandbox_checkpoint_chunks c JOIN sandbox_checkpoint_chunk_claims cl USING(tenant_id,sha256) WHERE cl.operation_id=$2 AND c.materialized_by='')`, budget.Aliases, op.ID); err != nil {
		return err
	}
	if used > budget.Limit {
		return ErrBudget
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_checkpoints(id,tenant_id,instance_id,source_sandbox_id,source_incarnation,source_run_id,manifest,source_config,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NOW()+$9*INTERVAL '1 second')`, op.ID, op.TenantID, op.InstanceID, op.SourceID, op.Incarnation, op.RunID, payload, op.Details, op.RetentionSeconds)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, c := range m.Chunks {
		if seen[c.SHA256] {
			continue
		}
		seen[c.SHA256] = true
		var claimed string
		if err := tx.GetContext(ctx, &claimed, `SELECT sha256 FROM sandbox_checkpoint_chunk_claims WHERE operation_id=$1 AND tenant_id=$2 AND sha256=$3`, op.ID, op.TenantID, c.SHA256); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sandbox_checkpoint_chunks SET retained_since=COALESCE(retained_since,NOW()),materialized_by=CASE WHEN materialized_by='' THEN $3 ELSE materialized_by END WHERE tenant_id=$1 AND sha256=$2`, op.TenantID, c.SHA256, op.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sandbox_checkpoint_chunk_refs(tenant_id,checkpoint_id,sha256) VALUES($1,$2,$3)`, op.TenantID, op.ID, c.SHA256); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sandbox_recovery_retention_refs(tenant_id,checkpoint_id,sha256,stored_bytes) VALUES($1,$2,$3,$4)`, op.TenantID, op.ID, c.SHA256, c.StoredBytes); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sandbox_recovery_usage(operation_id,tenant_id,meter,quantity,price_version)
 SELECT $1,$2,'materialized_bytes',COALESCE(SUM(c.logical_bytes),0),$3 FROM sandbox_checkpoint_chunks c JOIN sandbox_checkpoint_chunk_refs r USING(tenant_id,sha256)
 WHERE r.checkpoint_id=$1 AND c.materialized_by=$1 AND c.tenant_id=$2`, op.ID, op.TenantID, PriceVersion)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE sandbox_checkpoint_operations SET state='completed',reserved_bytes=0,scanned_bytes=scanned_bytes+$2,lease_owner=NULL,lease_expires_at=NULL,updated_at=NOW() WHERE id=$1`, op.ID, m.LogicalBytes)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) Fail(ctx context.Context, op *Operation, scanned int64) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkLease(ctx, tx, op); err != nil {
		return err
	}
	// Retry uses a new explicit request/budget. Automatic rescans must not
	// repeatedly consume unbounded CPU behind a failed user-visible operation.
	_, err = tx.ExecContext(ctx, `UPDATE sandbox_checkpoint_operations SET state='failed',error_code='capture_failed',reserved_bytes=0,scanned_bytes=scanned_bytes+$2,lease_owner=NULL,lease_expires_at=NULL,updated_at=NOW() WHERE id=$1`, op.ID, max(0, scanned))
	if err != nil {
		return err
	}
	return tx.Commit()
}
