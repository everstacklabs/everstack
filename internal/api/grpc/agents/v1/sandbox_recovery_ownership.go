package v1

import (
	"context"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/recovery"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func (s *Server) ownsHistoricalRecoveryRequest(ctx context.Context, scope sandbox.TenantInstanceScope, msg any) (bool, error) {
	if req, ok := msg.(*agentspb.ForkSandboxRequest); ok && s.lifecycleRepo != nil && validRecoveryKey(req.IdempotencyKey) {
		op, err := s.lifecycleRepo.GetFork(ctx, scope.SandboxTenantID(), scope.InstanceID, req.IdempotencyKey)
		// The handler rechecks the complete request hash before replaying it.
		return op != nil, err
	}
	if s.sandboxMgr == nil || s.sandboxMgr.RecoveryRepository() == nil {
		return false, nil
	}
	r := s.sandboxMgr.RecoveryRepository()
	owner := recovery.Scope{TenantID: scope.SandboxTenantID(), InstanceID: scope.InstanceID}
	switch req := msg.(type) {
	case *agentspb.CaptureSandboxCheckpointRequest:
		if validRecoveryKey(req.IdempotencyKey) {
			return r.HasCaptureRequest(ctx, owner, req.IdempotencyKey, req.SandboxId)
		}
	case *agentspb.ListSandboxCheckpointsRequest:
		points, err := r.List(ctx, owner, req.SandboxId)
		return len(points) > 0, err
	}
	return false, nil
}
