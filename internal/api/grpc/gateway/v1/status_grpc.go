package v1

import (
	"context"

	"connectrpc.com/connect"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

func (g *GrpcServer) GetGatewayInstanceStatus(ctx context.Context, req *gatewaypb.GetGatewayInstanceStatusRequest) (*gatewaypb.GetGatewayInstanceStatusResponse, error) {
	resp, err := g.base.GetGatewayInstanceStatus(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetTrialStatus(ctx context.Context, req *gatewaypb.GetTrialStatusRequest) (*gatewaypb.GetTrialStatusResponse, error) {
	resp, err := g.base.GetTrialStatus(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) GetLicenseMonitorStatus(ctx context.Context, req *gatewaypb.GetLicenseMonitorStatusRequest) (*gatewaypb.GetLicenseMonitorStatusResponse, error) {
	resp, err := g.base.GetLicenseMonitorStatus(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (g *GrpcServer) RefreshLicenseMonitor(ctx context.Context, req *gatewaypb.RefreshLicenseMonitorRequest) (*gatewaypb.RefreshLicenseMonitorResponse, error) {
	resp, err := g.base.RefreshLicenseMonitor(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}
