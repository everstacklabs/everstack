package sandbox

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	retentionpolicy "github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox/recovery"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	"github.com/everstacklabs/everstack/pkg/plans"
	"github.com/google/uuid"
)

// A wake derives one stable retry identity from the previous persisted guest
// run. The lifecycle commit persists the new run only after creation succeeds.
func (m *SandboxManager) prepareWakeIdentity(_ context.Context, id string, cfg *InstanceConfig) error {
	cfg.Fork = nil
	cfg.Restore = nil
	cfg.OwnerRunID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(cfg.TenantID+"\x00"+id+"\x00"+cfg.OwnerRunID+"\x00wake")).String()
	cfg.ProvisioningOperationID = "wake:" + cfg.OwnerRunID
	return nil
}

func (m *SandboxManager) RecoveryEnabled() bool {
	return os.Getenv("EVS_SANDBOX_RECOVERY_ENABLED") == "true" && m.RecoveryAvailable()
}

func (m *SandboxManager) RecoveryAvailable() bool {
	if m == nil || m.db == nil {
		return false
	}
	_, runner := m.backend.(FilesystemCheckpointRunner)
	_, store := m.snapshotStore().(*snapshot.ObjectStoreBacked)
	return runner && store
}
func (m *SandboxManager) RecoveryRepository() *recovery.Repository {
	if m == nil || m.db == nil {
		return nil
	}
	return recovery.NewRepository(m.db)
}
func (m *SandboxManager) RecoveryTier(tenant string) string { return m.resolveTenantTier(tenant) }

// RecoveryEstimateTier is only for the shadow price. The admission path
// deliberately falls back to Starter or a single tenant on lookup failure.
// Either fallback can misstate an organization-wide estimate.
func (m *SandboxManager) RecoveryEstimateTier(ctx context.Context, scope recovery.Scope) (string, error) {
	lookup := m.computeTierResolver.Load()
	if lookup == nil {
		return plans.CanonicalTier(m.RecoveryTier(scope.TenantID)), nil
	}
	// The managed resolver uses an organization key. SingleTenantScope
	// uses the tenant ID itself when the organization lookup fails.
	if scope.OrganizationID == "" || scope.OrganizationID == scope.TenantID {
		return "", errors.New("recovery estimate missing organization scope")
	}
	tier, err := (*lookup)(ctx, scope.TenantID)
	if err != nil {
		return "", err
	}
	if tier = plans.CanonicalTier(tier); tier == "" {
		return "", errors.New("recovery estimate missing plan")
	}
	return tier, nil
}

func (m *SandboxManager) RecoveryScope(ctx context.Context, tenant, instance string) recovery.Scope {
	organization := m.ConcurrencyScope(ctx, tenant)
	if organization.Key == "" {
		organization = SingleTenantScope(tenant)
	}
	return recovery.Scope{TenantID: tenant, InstanceID: instance, OrganizationID: organization.Key, Aliases: organization.Aliases}
}

// StartRecovery drains admitted work and collects expired objects even when
// new admissions are disabled, so rollback cannot strand recovery points.
func (m *SandboxManager) StartRecovery(ctx context.Context) {
	if !m.RecoveryAvailable() {
		return
	}
	worker := &recovery.Worker{Repo: m.RecoveryRepository(), Store: m.snapshotStore().(*snapshot.ObjectStoreBacked), Runner: m.backend.(FilesystemCheckpointRunner)}
	go worker.Run(ctx, func(err error) { logger.WithError(err).Warn("sandbox recovery worker failed") })
	go m.runBackupPolicies(ctx)
}

func (m *SandboxManager) runBackupPolicies(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !m.RecoveryEnabled() {
				continue
			}
			due, err := m.RecoveryRepository().ClaimPolicies(ctx)
			if err != nil {
				logger.WithError(err).Warn("sandbox backup scheduling failed")
				continue
			}
			for _, item := range due {
				var p recovery.BackupPolicy
				err := json.Unmarshal(item.Policy, &p)
				if err == nil {
					err = recovery.ValidatePolicy(m.RecoveryTier(item.TenantID), p)
				}
				if err == nil && p.Enabled {
					job, cancel := context.WithTimeout(ctx, 30*time.Second)
					_, err = m.CaptureCheckpoint(job, m.RecoveryScope(ctx, item.TenantID, item.InstanceID), item.SandboxID, fmt.Sprintf("schedule:%s:%d", item.SandboxID, item.Due.Unix()), p.Retention)
					cancel()
				}
				code := ""
				if err != nil {
					code = "scheduled_capture_skipped"
				}
				if err := m.RecoveryRepository().RecordPolicyResult(ctx, item, code); err != nil {
					logger.WithError(err).Warn("record backup policy result failed")
				}
			}
		}
	}
}

func (m *SandboxManager) CaptureCheckpoint(ctx context.Context, s recovery.Scope, id, key string, retention time.Duration) (*recovery.Operation, error) {
	// Scheduled admissions carry a persisted scope rather than an HTTP policy.
	// Resolve the instance when available so its policy cannot be bypassed.
	policyID := s.TenantID
	if s.InstanceID != "" {
		policyID = s.InstanceID
	}
	if retentionpolicy.Enabled(contextkeys.WithTenantID(ctx, policyID)) {
		return nil, retentionpolicy.ErrContentPersistence
	}
	if !m.RecoveryEnabled() {
		return nil, errors.New("filesystem recovery is not enabled")
	}
	a, err := recovery.ProposedAllowance(m.resolveTenantTier(s.TenantID))
	if err != nil {
		return nil, err
	}
	// Key the original intent, so a replay is unaffected by tier changes.
	intent, _ := json.Marshal(struct {
		Source    string
		Retention int64
	}{id, int64(retention / time.Second)})
	sum := sha256.Sum256(intent)
	digest := hex.EncodeToString(sum[:])
	repo := m.RecoveryRepository()
	if old, err := repo.ReplayCapture(ctx, s, key, digest); err != nil || old != nil {
		return old, err
	}
	if retention == 0 {
		retention = a.Retention
	}
	if retention <= 0 || retention > a.Retention {
		return nil, &ValidationError{"retention exceeds this tier's recovery limit"}
	}
	if err := m.RequireSandboxBilling(s.TenantID); err != nil {
		return nil, err
	}
	var row struct {
		Config      json.RawMessage
		Incarnation string `db:"workspace_incarnation"`
		Run         string `db:"workspace_run_id"`
	}
	err = m.db.GetContext(ctx, &row, `SELECT config,workspace_incarnation,workspace_run_id FROM sandbox_instances WHERE id=$1 AND tenant_id=$2 AND (COALESCE(instance_id,'')=$3 OR (COALESCE(instance_id,'')='' AND tenant_id=$3)) AND lifecycle_state='running' AND destroyed_at IS NULL`, id, s.TenantID, s.InstanceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, recovery.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var cfg InstanceConfig
	if err = json.Unmarshal(row.Config, &cfg); err != nil {
		return nil, err
	}
	live, err := m.backend.Status(ctx, id)
	if err != nil || live == nil || live.Config.TenantID != s.TenantID || live.Config.OwnerRunID == "" {
		return nil, errors.New("source runner cannot capture this sandbox")
	}
	// Never retain injected platform credentials as restore configuration.
	clean := InstanceConfig{Image: cfg.Image, CPULimit: cfg.CPULimit, MemoryMB: cfg.MemoryMB, DiskMB: cfg.DiskMB, TimeoutSeconds: cfg.TimeoutSeconds, WorkDir: cfg.WorkDir, NetworkMode: NetworkDeny}
	raw, err := json.Marshal(clean)
	if err != nil {
		return nil, err
	}
	if cfg.DiskMB <= 0 || cfg.DiskMB > 1<<20 {
		return nil, &ValidationError{"source disk size is outside checkpoint limits"}
	}
	policy, _, err := repo.GetPolicy(ctx, s, id)
	if err != nil {
		return nil, err
	}
	if policy.Enabled && policy.Retention < retention {
		retention = policy.Retention
	}
	return repo.AdmitCapture(ctx, recovery.CaptureAdmission{Scope: s, IdempotencyKey: key, RequestSHA256: digest, SourceID: id, Incarnation: row.Incarnation, RunID: row.Run, BackendRunID: live.Config.OwnerRunID, SourceConfig: raw, ScanBytes: cfg.DiskMB * (1 << 20), Retention: retention, Allowance: a, Policy: policy})
}

func (m *SandboxManager) CheckpointPlacement(ctx context.Context, id, tenant, operation, proposed string) (string, error) {
	if m.db == nil {
		return "", errors.New("durable checkpoint placement requires a database")
	}
	var target string
	err := m.db.GetContext(ctx, &target, `UPDATE sandbox_checkpoint_operations o SET placement_target=CASE WHEN placement_target='' THEN $4 ELSE placement_target END
 FROM sandbox_instances si WHERE o.id=$1 AND o.tenant_id=$2 AND o.child_sandbox_id=$3 AND o.kind IN ('restore','filesystem_fork') AND si.id=o.child_sandbox_id AND si.tenant_id=o.tenant_id AND si.lifecycle_state='creating'
 RETURNING o.placement_target`, operation, tenant, id, proposed)
	return target, err
}

func (m *SandboxManager) restoreCheckpoint(ctx context.Context, id string, cfg InstanceConfig) (*Instance, error) {
	spec := cfg.Restore
	store, ok := m.snapshotStore().(*snapshot.ObjectStoreBacked)
	if !ok {
		return nil, errors.New("checkpoint object storage unavailable")
	}
	runner, ok := m.backend.(FilesystemCheckpointRunner)
	if !ok {
		return nil, ErrUnsupportedBackend
	}
	// This reference was pinned atomically with the child slot. An already
	// admitted restore may finish after point expiry or user deletion.
	var raw json.RawMessage
	err := m.db.GetContext(ctx, &raw, `SELECT c.manifest FROM sandbox_checkpoints c JOIN sandbox_checkpoint_operations o ON o.checkpoint_id=c.id AND o.tenant_id=c.tenant_id JOIN sandbox_instances si ON si.id=o.child_sandbox_id AND si.tenant_id=o.tenant_id
 WHERE o.id=$1 AND o.child_sandbox_id=$2 AND o.tenant_id=$3 AND o.kind='restore' AND c.id=$4 AND c.objects_deleted_at IS NULL AND si.lifecycle_state='creating'`, spec.OperationID, id, cfg.TenantID, spec.CheckpointID)
	if err != nil {
		return nil, fmt.Errorf("checkpoint restore reservation unavailable: %w", err)
	}
	var manifest snapshot.FilesystemCheckpoint
	if err = json.Unmarshal(raw, &manifest); err != nil {
		return nil, err
	}
	stored, err := store.GetFilesystemCheckpoint(ctx, cfg.TenantID, spec.CheckpointID)
	if err != nil {
		return nil, err
	}
	if !snapshot.SameFilesystemCheckpoint(&manifest, stored) {
		return nil, errors.New("checkpoint catalog and object manifest differ")
	}
	cfg.Restore = nil
	job, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := store.RestoreFilesystemCheckpoint(job, cfg.TenantID, spec.CheckpointID, writer)
		writer.CloseWithError(err)
		done <- err
	}()
	inst, err := runner.ImportFilesystem(job, id, cfg, manifest.LogicalBytes, manifest.SHA256, reader)
	reader.CloseWithError(err)
	downloadErr := <-done
	if err != nil {
		return nil, err
	}
	if downloadErr != nil {
		return nil, downloadErr
	}
	return inst, nil
}
