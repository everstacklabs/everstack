package recovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

func (r *Repository) GetPolicy(ctx context.Context, s Scope, id string) (BackupPolicy, string, error) {
	var row struct {
		Policy    json.RawMessage
		LastError string `db:"last_error"`
	}
	err := r.db.GetContext(ctx, &row, `SELECT p.policy,COALESCE(NULLIF(p.last_error,''),
 (SELECT CASE WHEN o.state='failed' THEN 'scheduled_capture_failed' ELSE '' END FROM sandbox_checkpoint_operations o
  WHERE o.tenant_id=p.tenant_id AND o.instance_id=p.instance_id AND o.source_sandbox_id=p.sandbox_id AND o.kind='capture' AND o.idempotency_key LIKE 'schedule:%'
  ORDER BY o.created_at DESC,o.id DESC LIMIT 1),'') AS last_error
 FROM sandbox_backup_policies p WHERE p.tenant_id=$1 AND p.instance_id=$2 AND p.sandbox_id=$3`, s.TenantID, s.InstanceID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return BackupPolicy{}, "", nil
	}
	if err != nil {
		return BackupPolicy{}, "", err
	}
	var p BackupPolicy
	err = json.Unmarshal(row.Policy, &p)
	return p, row.LastError, err
}
func (r *Repository) PutPolicy(ctx context.Context, s Scope, id, tier string, p BackupPolicy) error {
	if err := ValidatePolicy(tier, p); err != nil {
		return err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var next *time.Time
	if p.Enabled && p.Interval > 0 {
		t := time.Now().Add(p.Interval)
		next = &t
	}
	res, err := r.db.ExecContext(ctx, `INSERT INTO sandbox_backup_policies(tenant_id,instance_id,sandbox_id,policy,price_version,next_capture_at)
 SELECT $1,$2,$3,$4,$5,$6 FROM sandbox_instances WHERE id=$3 AND tenant_id=$1 AND (COALESCE(instance_id,'')=$2 OR (COALESCE(instance_id,'')='' AND tenant_id=$2)) AND destroyed_at IS NULL
 ON CONFLICT(tenant_id,instance_id,sandbox_id) DO UPDATE SET policy=EXCLUDED.policy,price_version=EXCLUDED.price_version,next_capture_at=EXCLUDED.next_capture_at,claim_until=NULL,updated_at=NOW(),last_error=''`, s.TenantID, s.InstanceID, id, raw, PriceVersion, next)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

type DuePolicy struct {
	TenantID   string          `db:"tenant_id"`
	InstanceID string          `db:"instance_id"`
	SandboxID  string          `db:"sandbox_id"`
	Due        time.Time       `db:"due"`
	Policy     json.RawMessage `db:"policy"`
}

func (r *Repository) ClaimPolicies(ctx context.Context) ([]DuePolicy, error) {
	out := []DuePolicy{}
	// Lease this occurrence without advancing its durable due time. A crash
	// retries the same idempotency key, including after admission succeeded but
	// before its result was recorded. Late results cannot advance a newer policy.
	err := r.db.SelectContext(ctx, &out, `WITH due AS (
 SELECT tenant_id,instance_id,sandbox_id,next_capture_at FROM sandbox_backup_policies WHERE next_capture_at<=NOW() AND (claim_until IS NULL OR claim_until<=NOW()) ORDER BY next_capture_at FOR UPDATE SKIP LOCKED LIMIT 20)
 UPDATE sandbox_backup_policies p SET claim_until=NOW()+INTERVAL '2 minutes'
 FROM due WHERE p.tenant_id=due.tenant_id AND p.instance_id=due.instance_id AND p.sandbox_id=due.sandbox_id
 RETURNING p.tenant_id,p.instance_id,p.sandbox_id,due.next_capture_at AS due,p.policy`)
	return out, err
}
func (r *Repository) RecordPolicyResult(ctx context.Context, p DuePolicy, code string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sandbox_backup_policies SET last_error=$4,claim_until=NULL,
 next_capture_at=NOW()+GREATEST(60,(policy->>'interval')::numeric/1000000000)*INTERVAL '1 second'
 WHERE tenant_id=$1 AND instance_id=$2 AND sandbox_id=$3 AND next_capture_at=$5`, p.TenantID, p.InstanceID, p.SandboxID, code, p.Due)
	return err
}
