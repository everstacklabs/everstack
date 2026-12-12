package alerts

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	"github.com/everstacklabs/everstack/internal/enterprise"
	alertspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/alerts/v1"
)

// failingTargetsStore returns rules but cannot read their destinations.
type failingTargetsStore struct{ rulesStore }

func (s *failingTargetsStore) GetRuleTargetIDs(context.Context, string) ([]string, error) {
	return nil, errors.New("connection reset")
}

func (s *failingTargetsStore) GetAlertRule(_ context.Context, id, tenantID string) (*alerts.AlertRuleRecord, error) {
	for _, r := range s.rules {
		if r.ID == id && r.TenantID == tenantID {
			return r, nil
		}
	}
	return nil, nil
}

// A rule whose destinations could not be read must not come back as a rule
// with no destinations: clients read the set and write the full replacement.
func TestRuleTargetReadFailureIsAnError(t *testing.T) {
	enterprise.SetManagedGateway(false)
	store := &failingTargetsStore{rulesStore{rules: []*alerts.AlertRuleRecord{{ID: "r1", TenantID: "t", Name: "Spend"}}}}
	s := CreateServer(context.Background(), store, nil)
	s.SetFeatureGate(middleware.NewFeatureGateInterceptor(nil, "alerts", "Alerts", "dev").CheckWithPlan)

	if _, err := s.ListAlertRules(signedIn("t"), connect.NewRequest(&alertspb.ListAlertRulesRequest{})); connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("list: err = %v, want Internal", err)
	}
	if _, err := s.GetAlertRule(signedIn("t"), connect.NewRequest(&alertspb.GetAlertRuleRequest{Id: "r1"})); connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("get: err = %v, want Internal", err)
	}
}
