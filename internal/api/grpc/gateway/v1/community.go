package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/domain/provider_config"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/providers/billing"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// The self-hosted gateway uses locally configured keys. Its key budgets
// are enforced by the local ledger, independently of any external service.
func (s *Server) providerSpendConfig(_ *provider_config.Configuration) (billing.Sink, string) {
	if local := s.localMeterFor(); local.Active() {
		return local, billingmeter.ProvenanceBYOK
	}
	return nil, ""
}

func (*Server) billingProvenance(_ *provider_config.Configuration) string { return "" }

func (*Server) GetGatewayInstanceStatus(context.Context, *connect.Request[gatewaypb.GetGatewayInstanceStatusRequest]) (*connect.Response[gatewaypb.GetGatewayInstanceStatusResponse], error) {
	return connect.NewResponse(&gatewaypb.GetGatewayInstanceStatusResponse{Status: "inactive", Message: "Community Edition"}), nil
}

func (*Server) GetTrialStatus(context.Context, *connect.Request[gatewaypb.GetTrialStatusRequest]) (*connect.Response[gatewaypb.GetTrialStatusResponse], error) {
	return connect.NewResponse(&gatewaypb.GetTrialStatusResponse{Mode: "disabled", Message: "Community Edition"}), nil
}

func communityStatus() *gatewaypb.GetLicenseMonitorStatusResponse {
	return &gatewaypb.GetLicenseMonitorStatusResponse{
		Gateway:           &gatewaypb.GatewayStatus{Edition: enterprise.Edition()},
		AvailableFeatures: evaluationFeatures(enterprise.CEFeatureEnabled),
	}
}

func (*Server) GetLicenseMonitorStatus(context.Context, *connect.Request[gatewaypb.GetLicenseMonitorStatusRequest]) (*connect.Response[gatewaypb.GetLicenseMonitorStatusResponse], error) {
	return connect.NewResponse(communityStatus()), nil
}

func (*Server) RefreshLicenseMonitor(ctx context.Context, _ *connect.Request[gatewaypb.RefreshLicenseMonitorRequest]) (*connect.Response[gatewaypb.RefreshLicenseMonitorResponse], error) {
	if !contextkeys.HasVerifiedTenantPrincipal(ctx) {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	status := communityStatus()
	return connect.NewResponse(&gatewaypb.RefreshLicenseMonitorResponse{Gateway: status.Gateway, AvailableFeatures: status.AvailableFeatures}), nil
}

// Preserve the published service contract without exposing a remote control path.
func unsupportedInCommunity() error {
	return connect.NewError(connect.CodeUnimplemented, errors.New("unavailable in Community Edition"))
}

func (*Server) ActivateGatewayInstance(context.Context, *connect.Request[gatewaypb.ActivateGatewayInstanceRequest]) (*connect.Response[gatewaypb.ActivateGatewayInstanceResponse], error) {
	return nil, unsupportedInCommunity()
}

func (*Server) GetPlans(context.Context, *connect.Request[gatewaypb.GetPlansRequest]) (*connect.Response[gatewaypb.GetPlansResponse], error) {
	return nil, unsupportedInCommunity()
}

func (*Server) StoreUpgradeCallbackSecret(context.Context, *connect.Request[gatewaypb.StoreUpgradeCallbackSecretRequest]) (*connect.Response[gatewaypb.StoreUpgradeCallbackSecretResponse], error) {
	return nil, unsupportedInCommunity()
}

func (*Server) GetUpgradeCallbackSecret(context.Context, *connect.Request[gatewaypb.GetUpgradeCallbackSecretRequest]) (*connect.Response[gatewaypb.GetUpgradeCallbackSecretResponse], error) {
	return nil, unsupportedInCommunity()
}

func (*Server) ActivationCallback(context.Context, *connect.Request[gatewaypb.ActivationCallbackRequest]) (*connect.Response[gatewaypb.ActivationCallbackResponse], error) {
	return nil, unsupportedInCommunity()
}

func (*Server) SubscriptionStatusCallback(context.Context, *connect.Request[gatewaypb.SubscriptionStatusCallbackRequest]) (*connect.Response[gatewaypb.SubscriptionStatusCallbackResponse], error) {
	return nil, unsupportedInCommunity()
}
