package plans_test

import (
	"reflect"
	"testing"

	"github.com/everstacklabs/everstack/pkg/plans"
)

func TestAlertEntitlementsForTier(t *testing.T) {
	cfg, err := plans.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	for _, tier := range []string{"free", "basic", "pro", "enterprise", "unknown"} {
		t.Run(tier, func(t *testing.T) {
			got := cfg.AlertsForTier(tier)
			paid := tier == "basic" || tier == "pro" || tier == "enterprise"
			wantMax := 1
			wantTargets := []string{"slack", "discord", "google_chat", "email"}
			if paid {
				wantMax = -1
				wantTargets = append(wantTargets, "webhook", "channel", "teams", "pagerduty")
			}
			if got.MaxEnabledRules != wantMax || got.Unlimited() != paid || !reflect.DeepEqual(got.TargetTypes, wantTargets) {
				t.Fatalf("entitlements = %+v, want max %d, targets %v", got, wantMax, wantTargets)
			}
			for _, target := range []string{"email", "webhook", "channel", "unknown", ""} {
				want := target == "email" || (paid && (target == "webhook" || target == "channel"))
				if got.AllowsTargetType(target) != want {
					t.Errorf("AllowsTargetType(%q) = %v, want %v", target, !want, want)
				}
			}
			if tier != "unknown" {
				p, _ := cfg.GetPlan(tier)
				enabled := false
				for _, f := range p.Features {
					if f.Name == "alerts" {
						enabled = f.Enabled
					}
				}
				if !enabled {
					t.Fatal("alerts feature must be enabled")
				}
				if _, err := p.ToProtoUsageLimits(); err != nil {
					t.Fatalf("license limits rejected: %v", err)
				}
			}
		})
	}
}

func TestAlertEntitlementsFallback(t *testing.T) {
	free := plans.AlertEntitlements{MaxEnabledRules: 1, TargetTypes: []string{"email"}}
	for _, cfg := range []*plans.PlansConfig{
		nil,
		{},
		{Plans: map[string]plans.Plan{"basic": {Tier: "basic"}, "free": {Tier: "free", Alerts: &free}}},
	} {
		for _, tier := range []string{"basic", "free", "unknown"} {
			if got := cfg.AlertsForTier(tier); !reflect.DeepEqual(got, free) {
				t.Errorf("AlertsForTier(%q) = %+v, want %+v", tier, got, free)
			}
		}
	}
	if (plans.AlertEntitlements{}).Unlimited() {
		t.Fatal("zero value must not grant unlimited rules")
	}
}
