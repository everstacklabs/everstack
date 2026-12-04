package issuealerts

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/enterprise"
)

type issuePolicyStore struct{ rules []*alerts.AlertRuleRecord }

func (s *issuePolicyStore) ListAlertRules(_ context.Context, tenant string, _ *string, enabled *bool, _, _ int32) ([]*alerts.AlertRuleRecord, int32, error) {
	var out []*alerts.AlertRuleRecord
	for _, r := range s.rules {
		if r.TenantID == tenant && (enabled == nil || r.Enabled == *enabled) {
			out = append(out, r)
		}
	}
	return out, int32(len(out)), nil
}
func (s *issuePolicyStore) ListEnabledRulesByMetricPrefix(_ context.Context, tenant, _ string) ([]*alerts.AlertRuleRecord, error) {
	var out []*alerts.AlertRuleRecord
	for _, r := range s.rules {
		if r.TenantID == tenant && r.Enabled && r.Category == "issues" {
			out = append(out, r)
		}
	}
	return out, nil
}
func (s *issuePolicyStore) GetAlertRule(_ context.Context, id, tenant string) (*alerts.AlertRuleRecord, error) {
	for _, r := range s.rules {
		if r.ID == id && r.TenantID == tenant {
			return r, nil
		}
	}
	return nil, nil
}
func (s *issuePolicyStore) RecordDelivery(context.Context, string, int, float64) error {
	panic("an ineffective rule must not record delivery")
}

func TestIssueLoopRuleCap(t *testing.T) {
	for _, tc := range []struct {
		name, tier              string
		managed, exempt, capped bool
	}{
		{"free", "free", true, false, true}, {"basic", "basic", true, false, false}, {"exempt", "free", true, true, false}, {"self hosted", "free", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if enterprise.IsDev() && tc.managed {
				t.Skip("dev builds do not apply Cloud caps")
			}
			enterprise.SetManagedGateway(tc.managed)
			enterprise.SetPlanTierResolver(fakeOrgs{"tenant": {Tier: tc.tier, Exempt: tc.exempt}})
			t.Cleanup(func() { enterprise.SetManagedGateway(false); enterprise.SetPlanTierResolver(nil) })
			rule := &alerts.AlertRuleRecord{ID: "issue", TenantID: "tenant", Enabled: true, Category: "issues", Metric: alerts.IssueMetricNew, BuiltinKey: sql.NullString{String: "issue_new", Valid: true}, CreatedAt: time.Unix(2, 0)}
			store := &issuePolicyStore{rules: []*alerts.AlertRuleRecord{
				rule, {ID: "metric", TenantID: "tenant", Enabled: true, CreatedAt: time.Unix(1, 0)},
			}}
			loop := New(nil, nil, store, nil, nil, "")
			ctx := alerts.WithEntitlementPass(context.Background())
			selected, err := loop.activeIssueRules(ctx, "tenant")
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if tc.capped {
				want = 0
			}
			if len(selected) != want {
				t.Fatalf("selected=%v", selected)
			}
			if tc.capped {
				// No database or notifier is provided: a queued rule beyond the cap
				// must be skipped before either is reached.
				if err := loop.send(ctx, "tenant", &alerts.IssueDelivery{AlertEventRecord: alerts.AlertEventRecord{AlertRuleID: rule.ID}}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
