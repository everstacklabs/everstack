package v1

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"connectrpc.com/connect"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/google/uuid"
)

func (s *Server) ForkSandbox(ctx context.Context, req *connect.Request[agentspb.ForkSandboxRequest]) (*connect.Response[agentspb.ForkSandboxResponse], error) {
	if s.sandboxMgr == nil || !s.LifecycleRepoEnabled() || s.sandboxTriggerDB() == nil || os.Getenv("EVS_SANDBOX_FILESYSTEM_FORKS_ENABLED") != "true" {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("filesystem forks are not enabled on this deployment"))
	}
	msg := req.Msg
	if msg.GetMode() != "" && msg.GetMode() != "filesystem" {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("runtime forks require a qualified runner"))
	}
	if msg.GetSandboxId() == "" || strings.TrimSpace(msg.GetIdempotencyKey()) == "" || len(msg.GetIdempotencyKey()) > 128 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("sandbox_id and idempotency_key (1 to 128 bytes) are required"))
	}
	if err := sandbox.ValidateSandboxName(msg.GetName()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
	if err != nil {
		return nil, err
	}
	tenantID := scope.SandboxTenantID()
	if tenantID == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("tenant scope required"))
	}
	// Hash the caller's intent, not changing runtime state. A replay remains
	// valid after the parent has stopped or been deleted.
	intent, _ := json.Marshal(struct {
		Source, Name string
		Fast         bool
	}{msg.GetSandboxId(), msg.GetName(), msg.GetRequireReflink()})
	sum := sha256.Sum256(intent)
	digest := hex.EncodeToString(sum[:])
	if op, err := s.lifecycleRepo.GetFork(ctx, tenantID, scope.InstanceID, msg.GetIdempotencyKey()); err != nil {
		return nil, recoveryError(err)
	} else if op != nil {
		if op.RequestSHA256 != digest {
			return nil, connect.NewError(connect.CodeAlreadyExists, sandboxlc.ErrForkIdempotencyConflict)
		}
		return forkResponse(op), nil
	}
	parent := s.resolveSandboxByScope(ctx, msg.GetSandboxId(), scope)
	if parent == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	if _, ok := s.sandboxMgr.Backend().(sandbox.FilesystemForker); !ok {
		return nil, connect.NewError(connect.CodeUnimplemented, sandbox.ErrUnsupportedBackend)
	}
	if err := s.sandboxMgr.RequireSandboxBilling(tenantID); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	live, err := s.sandboxMgr.Backend().Status(ctx, parent.ID)
	if err != nil || live == nil || live.Config.TenantID != tenantID || live.Config.OwnerRunID == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("source must be running with a fork-capable runner"))
	}
	var owner struct {
		Incarnation string `db:"workspace_incarnation"`
		Run         string `db:"workspace_run_id"`
	}
	if err := s.sandboxTriggerDB().GetContext(ctx, &owner, `SELECT workspace_incarnation,workspace_run_id FROM sandbox_instances WHERE id=$1 AND tenant_id=$2 AND (COALESCE(instance_id,'')=$3 OR (COALESCE(instance_id,'')='' AND tenant_id=$3))`, parent.ID, tenantID, scope.InstanceID); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	opID, childRun := uuid.NewString(), uuid.NewString()
	sessionID := "fork_" + uuid.NewString()
	cfg := sandbox.SandboxConfig{Enabled: true, Image: parent.Config.Image, CPULimit: parent.Config.CPULimit, MemoryMB: parent.Config.MemoryMB, DiskMB: parent.Config.DiskMB, TimeoutSeconds: parent.Config.TimeoutSeconds, NetworkMode: string(sandbox.NetworkDeny), Name: msg.GetName()}
	clamped := s.sandboxMgr.ClampToGlobalLimitsForTenant(cfg, tenantID)
	if clamped.DiskMB < cfg.DiskMB {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("source disk exceeds this plan's fork limit"))
	}
	if err := s.sandboxMgr.ValidateSandboxMachineProfile(clamped, tenantID); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	ic := sandbox.InstanceConfig{Image: cfg.Image, CPULimit: clamped.CPULimit, MemoryMB: clamped.MemoryMB, DiskMB: cfg.DiskMB, TimeoutSeconds: cfg.TimeoutSeconds, NetworkMode: sandbox.NetworkDeny, WorkDir: parent.Config.WorkDir, TenantID: tenantID, SessionID: sessionID, Name: cfg.Name, OwnerRunID: childRun, ProvisioningOperationID: opID,
		Fork: &sandbox.FilesystemForkSpec{SourceID: parent.ID, SourceRunID: live.Config.OwnerRunID, RequireReflink: msg.GetRequireReflink(), OperationID: opID, ChildRunID: childRun}}
	raw, err := json.Marshal(ic)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	row := sandboxlc.Row{ID: "sbx_" + sessionID, SessionID: sessionID, TenantID: tenantID, Backend: s.sandboxMgr.Backend().Name(), Image: cfg.Image, Name: cfg.Name, Config: raw}
	op, err := s.lifecycleRepo.InsertFork(ctx, row, sandboxlc.ForkAdmission{OperationID: opID, InstanceID: scope.InstanceID, IdempotencyKey: msg.GetIdempotencyKey(), RequestSHA256: digest, SourceID: parent.ID, SourceIncarnation: owner.Incarnation, SourceRunID: owner.Run, ReservedBytes: cfg.DiskMB * 1024 * 1024}, s.sandboxMgr.ConcurrentSandboxLimit(tenantID), s.sandboxMgr.ConcurrencyScope(ctx, tenantID))
	if errors.Is(err, sandbox.ErrConcurrentSandboxLimit) {
		return nil, connect.NewError(connect.CodeResourceExhausted, err)
	}
	if errors.Is(err, sandboxlc.ErrForkIdempotencyConflict) {
		return nil, connect.NewError(connect.CodeAlreadyExists, err)
	}
	if err != nil {
		return nil, recoveryError(err)
	}
	return forkResponse(op), nil
}

func forkResponse(op *sandboxlc.ForkOperation) *connect.Response[agentspb.ForkSandboxResponse] {
	return connect.NewResponse(&agentspb.ForkSandboxResponse{OperationId: op.ID, SandboxId: op.ChildID, State: op.State})
}

func (g *GrpcServer) ForkSandbox(ctx context.Context, req *agentspb.ForkSandboxRequest) (*agentspb.ForkSandboxResponse, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.ForkSandbox(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
