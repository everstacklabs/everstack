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
