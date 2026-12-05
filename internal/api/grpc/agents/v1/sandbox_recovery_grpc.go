package v1

import (
	"context"

	"connectrpc.com/connect"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func (g *GrpcServer) CaptureSandboxCheckpoint(ctx context.Context, req *agentspb.CaptureSandboxCheckpointRequest) (*agentspb.SandboxRecoveryOperation, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.CaptureSandboxCheckpoint(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
func (g *GrpcServer) GetSandboxRecoveryOperation(ctx context.Context, req *agentspb.GetSandboxRecoveryOperationRequest) (*agentspb.SandboxRecoveryOperation, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.GetSandboxRecoveryOperation(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
func (g *GrpcServer) ListSandboxCheckpoints(ctx context.Context, req *agentspb.ListSandboxCheckpointsRequest) (*agentspb.ListSandboxCheckpointsResponse, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.ListSandboxCheckpoints(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
func (g *GrpcServer) DeleteSandboxCheckpoint(ctx context.Context, req *agentspb.DeleteSandboxCheckpointRequest) (*agentspb.DeleteSandboxCheckpointResponse, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.DeleteSandboxCheckpoint(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
func (g *GrpcServer) RestoreSandboxCheckpoint(ctx context.Context, req *agentspb.RestoreSandboxCheckpointRequest) (*agentspb.SandboxRecoveryOperation, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.RestoreSandboxCheckpoint(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
func (g *GrpcServer) GetSandboxBackupSettings(ctx context.Context, req *agentspb.GetSandboxBackupSettingsRequest) (*agentspb.SandboxBackupSettings, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.GetSandboxBackupSettings(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
func (g *GrpcServer) UpdateSandboxBackupPolicy(ctx context.Context, req *agentspb.UpdateSandboxBackupPolicyRequest) (*agentspb.SandboxBackupSettings, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.UpdateSandboxBackupPolicy(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
func (g *GrpcServer) EstimateSandboxRecoveryCost(ctx context.Context, req *agentspb.EstimateSandboxRecoveryCostRequest) (*agentspb.EstimateSandboxRecoveryCostResponse, error) {
	if err := g.base.checkSandboxOwnership(ctx, req); err != nil {
		return nil, connectToGRPCStatus(err)
	}
	resp, err := g.base.EstimateSandboxRecoveryCost(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, connectToGRPCStatus(err)
	}
	return resp.Msg, nil
}
