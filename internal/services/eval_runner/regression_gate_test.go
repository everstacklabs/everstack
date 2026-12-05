package eval_runner

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/alerts"
)

type regressionGateStore struct {
	alerts.AlertStore
	lookups int
}

func (s *regressionGateStore) GetAlertRuleByBuiltinKey(context.Context, string, string) (*alerts.AlertRuleRecord, error) {
	s.lookups++
	return nil, nil
}

func TestRegressionNotifierChecksTenantPlanBeforeReadingRules(t *testing.T) {
	s := &regressionGateStore{}
	n := NewAlertRegressionNotifier(s, nil)
	n.SetGate(func(_ context.Context, tenant string) (bool, error) {
		switch tenant {
		case "paid":
			return true, nil
		case "unavailable":
			return false, errors.New("unavailable")
		default:
			return false, nil
		}
	})
	for _, tenant := range []string{"free", "unavailable", "paid"} {
		n.NotifyRegression(context.Background(), tenant, "run", &RegressionResult{})
	}
	if s.lookups != 1 {
		t.Fatalf("rule lookups = %d, want only the paid tenant", s.lookups)
	}
}
