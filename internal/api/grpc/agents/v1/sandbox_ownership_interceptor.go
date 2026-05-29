package v1

import (
	"context"
	"fmt"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// sandboxIDCarrier is implemented by every generated request message that
// targets a specific sandbox (GetSandboxInstanceRequest, StopSandboxRequest,
// GetSandboxPreviewUrlRequest, etc. all expose GetSandboxId).
type sandboxIDCarrier interface {
	GetSandboxId() string
}

// sandboxOwnershipInterceptor returns a ConnectRPC unary interceptor that
// enforces tenant/instance ownership of the sandbox addressed by a request.
//
// For any unary RPC whose request carries a non-empty sandbox id, it resolves
// that sandbox SCOPED to the caller's tenant (the auth context tenant_id, which
// is the instance_id in cloud multi-instance mode) and rejects with CodeNotFound
// if the caller's tenant does not own it. This closes the cross-tenant /
// cross-instance access vector at the transport layer, uniformly across every
// current and future sandbox RPC method — the ConnectRPC counterpart of the
// RequireSandboxOwnership HTTP middleware.
//
// Rollout: when sandboxOwnershipEnforce is false (default) the interceptor only
// audit-logs would-be rejections and lets the request through, so the control
// can be observed in production before it is allowed to return errors. Flip it
// on with SetSandboxOwnershipEnforce once per-request instance resolution is
// deterministic.
//
// Requests that do not target a sandbox (CreateSandbox, ListSandboxInstances,
// non-sandbox RPCs) pass through untouched.
func (s *Server) sandboxOwnershipInterceptor() connect.Interceptor {
	return connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			carrier, ok := req.Any().(sandboxIDCarrier)
			if !ok {
				return next(ctx, req)
			}
			sandboxID := carrier.GetSandboxId()
			if sandboxID == "" || s.sandboxMgr == nil {
				return next(ctx, req)
			}

			procedure := req.Spec().Procedure
			tenantID, err := s.resolveTenantID(ctx, "")
			if err != nil {
				if s.sandboxOwnershipEnforce {
					return nil, err
				}
				logger.WithFields("procedure", procedure, "sandbox_id", sandboxID, "error", err.Error()).
					Warn("sandbox_ownership(audit): no tenant context; would reject")
				return next(ctx, req)
			}

			if !s.sandboxOwnedByTenant(ctx, sandboxID, tenantID) {
				if s.sandboxOwnershipEnforce {
					// 404 (not 403) so we do not confirm the existence of
					// another tenant/instance's sandbox.
					return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("sandbox not found"))
				}
				logger.WithFields("procedure", procedure, "sandbox_id", sandboxID, "caller_tenant", tenantID).
					Warn("sandbox_ownership(audit): caller does not own sandbox; would reject")
			}
			return next(ctx, req)
		}
	})
}

// sandboxOwnedByTenant reports whether a sandbox addressed by id/name/short_code
// is owned by tenantID, checking the in-memory map first then the DB. Both
// lookups are tenant-scoped.
func (s *Server) sandboxOwnedByTenant(ctx context.Context, sandboxID, tenantID string) bool {
	if _, ok := s.sandboxMgr.GetBySandboxIDOrNameScoped(sandboxID, tenantID); ok {
		return true
	}
	if inst, err := s.sandboxMgr.LookupInstanceByIDFromDBScoped(ctx, sandboxID, tenantID); err == nil && inst != nil {
		return true
	}
	return false
}
