package v1

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/enterprise"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// Run the routing and stream accounting assertions on estimated BYOK
// spend. Community Edition must never debit a wallet for these requests.
const meteredTestSource = billingmeter.ProvenanceBYOK

func meteredTestCost(u billingmeter.SettleUnit) int64 {
	if u.Micros != 0 {
		panic("local attempt carried a wallet charge")
	}
	if u.Attempt == nil || u.Attempt.EstCostMicros == nil {
		return 0
	}
	return *u.Attempt.EstCostMicros
}

func TestCommunityStatusAndActivation(t *testing.T) {
	ctx := context.Background()
	s := &Server{}
	status, err := s.GetLicenseMonitorStatus(ctx, connect.NewRequest(&gatewaypb.GetLicenseMonitorStatusRequest{}))
	if err != nil || status.Msg.GetGateway().GetEdition() != "ce" || status.Msg.GetLicense() != nil {
		t.Fatalf("unexpected community status: %v %v", status, err)
	}
	for _, key := range []string{"evaluations", "prompt_management"} {
		if (status.Msg.AvailableFeatures[key] != nil) != enterprise.CEFeatureEnabled(key) {
			t.Errorf("wrong visibility for %s", key)
		}
	}
	if _, err := s.RefreshLicenseMonitor(ctx, connect.NewRequest(&gatewaypb.RefreshLicenseMonitorRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous refresh: %v", err)
	}
	if _, err := s.ActivateGatewayInstance(ctx, connect.NewRequest(&gatewaypb.ActivateGatewayInstanceRequest{})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("activation allowed: %v", err)
	}
	if _, err := s.ActivationCallback(ctx, connect.NewRequest(&gatewaypb.ActivationCallbackRequest{})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("activation callback: %v", err)
	}
	if _, err := s.SubscriptionStatusCallback(ctx, connect.NewRequest(&gatewaypb.SubscriptionStatusCallbackRequest{})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("subscription callback: %v", err)
	}
}
