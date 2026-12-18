package v1

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/recovery"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func recoveryError(err error) error {
	code := connect.CodeInternal
	switch {
	case errors.Is(err, recovery.ErrNotFound):
		code = connect.CodeNotFound
	case errors.Is(err, recovery.ErrConflict), errors.Is(err, sandboxlc.ErrForkIdempotencyConflict):
		code = connect.CodeAlreadyExists
	case errors.Is(err, recovery.ErrBudget), errors.Is(err, sandbox.ErrConcurrentSandboxLimit):
		code = connect.CodeResourceExhausted
	case errors.Is(err, sandbox.ErrSandboxBillingRequired), errors.Is(err, sandbox.ErrTenantPaused):
		code = connect.CodeFailedPrecondition
	case sandbox.IsValidationError(err):
		code = connect.CodeInvalidArgument
	}
	if code == connect.CodeInternal {
		return connect.NewError(code, errors.New("sandbox recovery operation failed"))
	}
	return connect.NewError(code, err)
}
func (s *Server) recoveryContext(ctx context.Context) (recovery.Scope, *recovery.Repository, error) {
	if s.sandboxMgr == nil || s.sandboxMgr.RecoveryRepository() == nil {
		return recovery.Scope{}, nil, connect.NewError(connect.CodeUnavailable, errors.New("sandbox recovery catalog unavailable"))
	}
	scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return recovery.Scope{}, nil, err
	}
	if scope.SandboxTenantID() == "" {
		return recovery.Scope{}, nil, connect.NewError(connect.CodeUnauthenticated, errors.New("tenant scope required"))
	}
	return s.sandboxMgr.RecoveryScope(ctx, scope.SandboxTenantID(), scope.InstanceID), s.sandboxMgr.RecoveryRepository(), nil
}
func validRecoveryKey(key string) bool { return strings.TrimSpace(key) != "" && len(key) <= 128 }
func recoveryOperation(op *recovery.Operation) *agentspb.SandboxRecoveryOperation {
	checkpoint := op.CheckpointID.String
	if op.Kind == "capture" && op.State == "completed" {
		checkpoint = op.ID
	}
	id := op.SourceID
	if op.ChildID.Valid {
		id = op.ChildID.String
	}
	return &agentspb.SandboxRecoveryOperation{OperationId: op.ID, Kind: op.Kind, State: op.State, SandboxId: id, CheckpointId: checkpoint, ErrorCode: op.ErrorCode}
}
func (s *Server) CaptureSandboxCheckpoint(ctx context.Context, req *connect.Request[agentspb.CaptureSandboxCheckpointRequest]) (*connect.Response[agentspb.SandboxRecoveryOperation], error) {
	scope, _, err := s.recoveryContext(ctx)
	if err != nil {
		return nil, err
	}
	if !s.sandboxMgr.RecoveryEnabled() {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("filesystem checkpoint captures are not enabled"))
	}
	if req.Msg.GetSandboxId() == "" || !validRecoveryKey(req.Msg.GetIdempotencyKey()) || req.Msg.RetentionSeconds < 0 || req.Msg.RetentionSeconds > 31*86400 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("valid sandbox_id, idempotency_key and retention_seconds required"))
	}
	op, err := s.sandboxMgr.CaptureCheckpoint(ctx, scope, req.Msg.SandboxId, req.Msg.IdempotencyKey, time.Duration(req.Msg.RetentionSeconds)*time.Second)
	if err != nil {
		return nil, recoveryError(err)
	}
	return connect.NewResponse(recoveryOperation(op)), nil
}
func (s *Server) GetSandboxRecoveryOperation(ctx context.Context, req *connect.Request[agentspb.GetSandboxRecoveryOperationRequest]) (*connect.Response[agentspb.SandboxRecoveryOperation], error) {
	scope, repo, err := s.recoveryContext(ctx)
	if err != nil {
		return nil, err
	}
	op, err := repo.GetOperation(ctx, scope, req.Msg.OperationId)
	if err != nil {
		return nil, recoveryError(err)
	}
	return connect.NewResponse(recoveryOperation(op)), nil
}
func (s *Server) ListSandboxCheckpoints(ctx context.Context, req *connect.Request[agentspb.ListSandboxCheckpointsRequest]) (*connect.Response[agentspb.ListSandboxCheckpointsResponse], error) {
	scope, repo, err := s.recoveryContext(ctx)
	if err != nil {
		return nil, err
	}
	items, err := repo.List(ctx, scope, req.Msg.SandboxId)
	if err != nil {
		return nil, recoveryError(err)
	}
	resp := &agentspb.ListSandboxCheckpointsResponse{}
	for _, item := range items {
		var m snapshot.FilesystemCheckpoint
		if err = json.Unmarshal(item.Manifest, &m); err != nil {
			return nil, recoveryError(err)
		}
		resp.Checkpoints = append(resp.Checkpoints, &agentspb.SandboxCheckpoint{Id: item.ID, SourceSandboxId: item.SourceID, Kind: "filesystem", LogicalBytes: m.LogicalBytes, StoredBytes: m.StoredBytes, CreatedAt: timestamppb.New(item.CreatedAt), ExpiresAt: timestamppb.New(item.ExpiresAt)})
	}
	return connect.NewResponse(resp), nil
}
func (s *Server) DeleteSandboxCheckpoint(ctx context.Context, req *connect.Request[agentspb.DeleteSandboxCheckpointRequest]) (*connect.Response[agentspb.DeleteSandboxCheckpointResponse], error) {
	scope, repo, err := s.recoveryContext(ctx)
	if err != nil {
		return nil, err
	}
	if err = repo.Delete(ctx, scope, req.Msg.CheckpointId); err != nil {
		return nil, recoveryError(err)
	}
	return connect.NewResponse(&agentspb.DeleteSandboxCheckpointResponse{}), nil
}
func (s *Server) RestoreSandboxCheckpoint(ctx context.Context, req *connect.Request[agentspb.RestoreSandboxCheckpointRequest]) (*connect.Response[agentspb.SandboxRecoveryOperation], error) {
	scope, repo, err := s.recoveryContext(ctx)
	if err != nil {
		return nil, err
	}
	if !s.sandboxMgr.RecoveryAvailable() || !s.LifecycleRepoEnabled() {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("filesystem restores are not enabled"))
	}
	msg := req.Msg
	if msg.CheckpointId == "" || !validRecoveryKey(msg.IdempotencyKey) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("checkpoint_id and idempotency_key required"))
	}
	if err = sandbox.ValidateSandboxName(msg.Name); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	intent, _ := json.Marshal(struct{ Checkpoint, Name string }{msg.CheckpointId, msg.Name})
	sum := sha256.Sum256(intent)
	digest := hex.EncodeToString(sum[:])
	if old, err := s.lifecycleRepo.GetRestore(ctx, scope.TenantID, scope.InstanceID, msg.IdempotencyKey); err != nil {
		return nil, recoveryError(err)
	} else if old != nil {
		if old.RequestSHA256 != digest {
			return nil, recoveryError(recovery.ErrConflict)
		}
		return connect.NewResponse(&agentspb.SandboxRecoveryOperation{OperationId: old.ID, Kind: "restore", State: old.State, SandboxId: old.ChildID, CheckpointId: msg.CheckpointId}), nil
	}
	point, err := repo.Get(ctx, scope, msg.CheckpointId)
	if err != nil {
		return nil, recoveryError(err)
	}
	var manifest snapshot.FilesystemCheckpoint
	var parent sandbox.InstanceConfig
	if err = json.Unmarshal(point.Manifest, &manifest); err != nil {
		return nil, recoveryError(err)
	}
	if err = json.Unmarshal(point.SourceConfig, &parent); err != nil {
		return nil, recoveryError(err)
	}
	if err = s.sandboxMgr.RequireSandboxBilling(scope.TenantID); err != nil {
		return nil, recoveryError(err)
	}
	cfg := sandbox.SandboxConfig{Enabled: true, Image: parent.Image, CPULimit: parent.CPULimit, MemoryMB: parent.MemoryMB, DiskMB: parent.DiskMB, NetworkMode: string(sandbox.NetworkDeny)}
	cfg = s.sandboxMgr.ClampToGlobalLimitsForTenant(cfg, scope.TenantID)
	if cfg.DiskMB < parent.DiskMB {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("checkpoint disk exceeds this tier's sandbox limit"))
	}
	if err = s.sandboxMgr.ValidateSandboxMachineProfile(cfg, scope.TenantID); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	allowance, err := recovery.ProposedAllowance(s.sandboxMgr.RecoveryTier(scope.TenantID))
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	operation, session, run := uuid.NewString(), "restore_"+uuid.NewString(), uuid.NewString()
	child := sandbox.InstanceConfig{Image: parent.Image, CPULimit: cfg.CPULimit, MemoryMB: cfg.MemoryMB, DiskMB: cfg.DiskMB, TimeoutSeconds: parent.TimeoutSeconds, NetworkMode: sandbox.NetworkDeny, WorkDir: parent.WorkDir, TenantID: scope.TenantID, SessionID: session, Name: msg.Name, OwnerRunID: run, ProvisioningOperationID: operation, Restore: &sandbox.FilesystemRestoreSpec{CheckpointID: point.ID, OperationID: operation}}
	raw, _ := json.Marshal(child)
	row := sandboxlc.Row{ID: "sbx_" + session, SessionID: session, TenantID: scope.TenantID, Backend: s.sandboxMgr.Backend().Name(), Image: parent.Image, Name: msg.Name, Config: raw}
	op, err := s.lifecycleRepo.InsertFork(ctx, row, sandboxlc.ForkAdmission{OperationID: operation, InstanceID: scope.InstanceID, IdempotencyKey: msg.IdempotencyKey, RequestSHA256: digest, SourceID: point.SourceID, SourceIncarnation: manifest.Owner.Incarnation, SourceRunID: manifest.Owner.RunID, ReservedBytes: manifest.LogicalBytes, CheckpointID: point.ID, WorkLimit: allowance.WorkBytes}, s.sandboxMgr.ConcurrentSandboxLimit(scope.TenantID), s.sandboxMgr.ConcurrencyScope(ctx, scope.TenantID))
	if err != nil {
		return nil, recoveryError(err)
	}
	return connect.NewResponse(&agentspb.SandboxRecoveryOperation{OperationId: op.ID, Kind: "restore", State: op.State, SandboxId: op.ChildID, CheckpointId: point.ID}), nil
}

func policyProto(p recovery.BackupPolicy) *agentspb.SandboxBackupPolicy {
	return &agentspb.SandboxBackupPolicy{Enabled: p.Enabled, IntervalSeconds: int64(p.Interval / time.Second), RetentionSeconds: int64(p.Retention / time.Second), MaxRecoveryPoints: int32(p.MaxRecoveryPoints), MaxStoredBytes: p.MaxStoredBytes, MaxWorkBytes: p.MaxWorkBytes, BeforeRiskyAction: p.BeforeRiskyAction, Required: p.Required}
}
func (s *Server) GetSandboxBackupSettings(ctx context.Context, req *connect.Request[agentspb.GetSandboxBackupSettingsRequest]) (*connect.Response[agentspb.SandboxBackupSettings], error) {
	scope, repo, err := s.recoveryContext(ctx)
	if err != nil {
		return nil, err
	}
	authScope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return nil, err
	}
	if s.resolveSandboxByScope(ctx, req.Msg.SandboxId, authScope) == nil {
		return nil, recoveryError(recovery.ErrNotFound)
	}
	tier := s.sandboxMgr.RecoveryTier(scope.TenantID)
	a, err := recovery.ProposedAllowance(tier)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	p, last, err := repo.GetPolicy(ctx, scope, req.Msg.SandboxId)
	if err != nil {
		return nil, recoveryError(err)
	}
	_, forker := s.sandboxMgr.Backend().(sandbox.FilesystemForker)
	return connect.NewResponse(&agentspb.SandboxBackupSettings{CaptureEnabled: s.sandboxMgr.RecoveryEnabled(), RestoreEnabled: s.sandboxMgr.RecoveryAvailable() && s.LifecycleRepoEnabled(), FilesystemForkEnabled: forker && s.LifecycleRepoEnabled() && os.Getenv("EVS_SANDBOX_FILESYSTEM_FORKS_ENABLED") == "true", RuntimeForkEnabled: false, ShadowBilling: true, PriceVersion: recovery.PriceVersion, Tier: tier, Policy: policyProto(p), IncludedRetainedBytes: a.RetainedBytes, IncludedWorkBytes: a.WorkBytes, MaxRetentionSeconds: int64(a.Retention / time.Second), MaxRecoveryPoints: int32(a.RecoveryPoints), CapturesPerDay: int32(a.CapturesPerDay), MaxConcurrentCaptures: int32(a.Concurrency), MinimumIntervalSeconds: int64(a.MinimumInterval / time.Second), LastPolicyError: last, MonthlyScanBytes: a.ScanBytes}), nil
}
func (s *Server) UpdateSandboxBackupPolicy(ctx context.Context, req *connect.Request[agentspb.UpdateSandboxBackupPolicyRequest]) (*connect.Response[agentspb.SandboxBackupSettings], error) {
	scope, repo, err := s.recoveryContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.Policy == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("policy required"))
	}
	p := req.Msg.Policy
	if p.IntervalSeconds < 0 || p.IntervalSeconds > 31*86400 || p.RetentionSeconds < 0 || p.RetentionSeconds > 31*86400 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("policy duration out of range"))
	}
	policy := recovery.BackupPolicy{Enabled: p.Enabled, Interval: time.Duration(p.IntervalSeconds) * time.Second, Retention: time.Duration(p.RetentionSeconds) * time.Second, MaxRecoveryPoints: int(p.MaxRecoveryPoints), MaxStoredBytes: p.MaxStoredBytes, MaxWorkBytes: p.MaxWorkBytes, BeforeRiskyAction: p.BeforeRiskyAction, Required: p.Required}
	if policy.Enabled && !s.sandboxMgr.RecoveryEnabled() {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("filesystem recovery is not enabled"))
	}
	tier := s.sandboxMgr.RecoveryTier(scope.TenantID)
	if err = recovery.ValidatePolicy(tier, policy); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err = repo.PutPolicy(ctx, scope, req.Msg.SandboxId, tier, policy); err != nil {
		return nil, recoveryError(err)
	}
	return s.GetSandboxBackupSettings(ctx, connect.NewRequest(&agentspb.GetSandboxBackupSettingsRequest{SandboxId: req.Msg.SandboxId}))
}
func (s *Server) EstimateSandboxRecoveryCost(ctx context.Context, req *connect.Request[agentspb.EstimateSandboxRecoveryCostRequest]) (*connect.Response[agentspb.EstimateSandboxRecoveryCostResponse], error) {
	scope, repo, err := s.recoveryContext(ctx)
	if err != nil {
		return nil, err
	}
	tier, err := s.sandboxMgr.RecoveryEstimateTier(ctx, scope)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("sandbox recovery estimate unavailable"))
	}
	allowance, err := recovery.ProposedAllowance(tier)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	usage, scanned, start, err := repo.MonthUsage(ctx, scope, time.Now(), allowance.RetainedBytes)
	if err != nil {
		return nil, recoveryError(err)
	}
	estimate, err := recovery.EstimateUsage(tier, usage)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&agentspb.EstimateSandboxRecoveryCostResponse{PriceVersion: estimate.PriceVersion, Shadow: true, StorageUsd: estimate.StorageUSD, WorkUsd: estimate.WorkUSD, TotalUsd: estimate.TotalUSD, ChargeUsd: estimate.ChargeUSD, RetainedByteSeconds: usage.RetainedByteSeconds, MaterializedBytes: usage.MaterializedBytes, RestoredBytes: usage.RestoredBytes, ScannedBytes: scanned, PeriodStart: timestamppb.New(start)}), nil
}
