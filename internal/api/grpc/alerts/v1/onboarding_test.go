package alerts

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/onboarding/onboardingtest"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
)

func TestOnboardingAlertCreated(t *testing.T) {
	recorder := onboardingtest.Install(t)
	s := CreateServer(context.Background(), &capStore{}, nil)
	_, err := s.CreateAlertRule(tenantCtx(), connect.NewRequest(&pb.CreateAlertRuleRequest{Name: "Errors", Metric: "error_rate"}))
	if err != nil {
		t.Fatal(err)
	}
	recorder.Want(t, "tenant-1", "t3")
	_, err = s.CreateAlertRule(tenantCtx(), connect.NewRequest(&pb.CreateAlertRuleRequest{Name: "Errors again", Metric: "error_rate"}))
	if err != nil {
		t.Fatal(err)
	}
	recorder.None(t)
}
