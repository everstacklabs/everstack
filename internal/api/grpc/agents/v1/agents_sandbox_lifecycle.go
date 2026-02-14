package v1

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// StopSandbox stops a running sandbox, preserving its workspace snapshot for revival.
func (s *Server) StopSandbox(ctx context.Context, req *connect.Request[agentspb.StopSandboxRequest]) (*connect.Response[agentspb.StopSandboxResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, ErrSandboxNotConfigured)
	}

	sandboxID := req.Msg.SandboxId
	if sandboxID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrSandboxIDRequired)
	}

	if err := s.sandboxMgr.StopSandbox(ctx, sandboxID); err != nil {
		return nil, mapLifecycleError(err)
	}

	return connect.NewResponse(&agentspb.StopSandboxResponse{
		Success: true,
		Message: "Sandbox stopped",
	}), nil
}

// ReviveSandbox restores a stopped sandbox from its workspace snapshot.
func (s *Server) ReviveSandbox(ctx context.Context, req *connect.Request[agentspb.ReviveSandboxRequest]) (*connect.Response[agentspb.ReviveSandboxResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, ErrSandboxNotConfigured)
	}

	sandboxID := req.Msg.SandboxId
	if sandboxID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrSandboxIDRequired)
	}

	inst, err := s.sandboxMgr.ReviveSandbox(ctx, sandboxID)
	if err != nil {
		return nil, mapLifecycleError(err)
	}

	pbInst := &agentspb.SandboxInstance{
		Id:             inst.ID,
		Backend:        inst.Backend,
		ContainerId:    inst.ContainerID,
		Image:          inst.Config.Image,
		Status:         agentspb.SandboxStatus_SANDBOX_STATUS_RUNNING,
		CreatedAt:      timestamppb.New(inst.CreatedAt),
		ExpiresAt:      timestamppb.New(inst.ExpiresAt),
		Name:           inst.Name,
		LifecycleState: inst.LifecycleState,
	}

	return connect.NewResponse(&agentspb.ReviveSandboxResponse{
		Instance: pbInst,
	}), nil
}

// TerminateSandbox permanently destroys a sandbox (non-revivable).
func (s *Server) TerminateSandbox(ctx context.Context, req *connect.Request[agentspb.TerminateSandboxRequest]) (*connect.Response[agentspb.TerminateSandboxResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, ErrSandboxNotConfigured)
	}

	sandboxID := req.Msg.SandboxId
	if sandboxID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrSandboxIDRequired)
	}

	if err := s.sandboxMgr.TerminateSandbox(ctx, sandboxID); err != nil {
		return nil, mapLifecycleError(err)
	}

	return connect.NewResponse(&agentspb.TerminateSandboxResponse{
		Success: true,
		Message: "Sandbox terminated",
	}), nil
}

func mapLifecycleError(err error) error {
	switch {
	case errors.Is(err, sandbox.ErrLifecycleTransitionRejected):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, sandbox.ErrUnsupportedBackend):
		return connect.NewError(connect.CodeUnimplemented, err)
	case strings.Contains(strings.ToLower(err.Error()), "not found"):
		return connect.NewError(connect.CodeNotFound, err)
	default:
		return connect.NewError(connect.CodeInternal, err)
	}
}
