package enterprise

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/billingidentity"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func TestManagedAlertEntitlements(t *testing.T) {
	SetManagedGateway(true)
	t.Cleanup(func() { SetManagedGateway(false); SetPlanTierResolver(nil) })
	SetPlanTierResolver(fakeOrgResolver{
		scopes: map[string]OrgScope{
			"free": {Tier: "free"}, "basic": {Tier: " Basic "}, "exempt": {Tier: "free", Exempt: true}, "unknown": {Tier: "unknown"},
		},
		errs: map[string]error{"orphan": billingidentity.ErrNoOrganization, "contested": billingidentity.ErrContestedTenant, "down": errors.New("offline")},
	})
	for _, tc := range []struct {
		tenant           string
		max              int
		webhook, wantErr bool
	}{
		{"free", 1, false, false}, {"basic", -1, true, false}, {"exempt", -1, true, false},
		{"unknown", 1, false, false}, {"orphan", 0, false, false}, {"contested", 0, false, false}, {"down", 0, false, true},
	} {
		t.Run(tc.tenant, func(t *testing.T) {
			p, applies, err := ManagedAlertEntitlements(signedIn(tc.tenant))
			if IsDev() {
				if applies || err != nil {
					t.Fatalf("dev: applies=%v err=%v", applies, err)
				}
				return
			}
			if !applies || errors.Is(err, ErrPlanLookupUnavailable) != tc.wantErr {
				t.Fatalf("applies=%v err=%v", applies, err)
			}
			if tc.wantErr {
				return
			}
			if p.MaxEnabledRules != tc.max || p.AllowsTargetType("webhook") != tc.webhook || p.AllowsTargetType("email") != (tc.max != 0) {
				t.Fatalf("policy=%+v", p)
			}
			bg, _, err := ManagedAlertEntitlementsForTenant(context.Background(), tc.tenant)
			if err != nil || bg.MaxEnabledRules != p.MaxEnabledRules {
				t.Fatalf("background policy=%+v err=%v", bg, err)
			}
		})
	}
	if !IsDev() {
		bare := contextkeys.WithTenantID(context.Background(), "basic")
		p, _, err := ManagedAlertEntitlements(bare)
		if err != nil || p.MaxEnabledRules != 1 {
			t.Fatalf("untrusted tenant policy=%+v err=%v", p, err)
		}
		SetPlanTierResolver(nil)
		if _, _, err := ManagedAlertEntitlements(signedIn("free")); !errors.Is(err, ErrPlanLookupUnavailable) {
			t.Fatalf("nil resolver: %v", err)
		}
	}
	SetManagedGateway(false)
	if _, applies, err := ManagedAlertEntitlements(signedIn("free")); applies || err != nil {
		t.Fatalf("self-hosted: applies=%v err=%v", applies, err)
	}
}
