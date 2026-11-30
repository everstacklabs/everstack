package enterprise

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/billingidentity"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

type fakeOrgResolver struct {
	scopes map[string]OrgScope
	errs   map[string]error
}

func (f fakeOrgResolver) PlanTier(_ context.Context, tenantID string) (string, bool) {
	s, ok := f.scopes[tenantID]
	return s.Tier, ok
}

func (f fakeOrgResolver) ResolveOrgScope(_ context.Context, tenantID string) (OrgScope, error) {
	if err, ok := f.errs[tenantID]; ok {
		return OrgScope{}, err
	}
	return f.scopes[tenantID], nil
}

func signedIn(tenant string) context.Context {
	ctx := contextkeys.WithTenantID(context.Background(), tenant)
	ctx = contextkeys.WithUserID(ctx, "u1")
	return contextkeys.WithTenantAuthenticated(ctx)
}

// custom_dashboards is listed in plans.json as enabled on the enterprise plan
// only; the managed check must read exactly that.
func TestManagedFeature_ReadsThePlan(t *testing.T) {
	SetManagedGateway(true)
	t.Cleanup(func() { SetManagedGateway(false); SetPlanTierResolver(nil) })
	if IsDev() {
		// Development builds intentionally defer to the local license check.
		enabled, applies, err := ManagedFeature(signedIn("t-free"), "custom_dashboards")
		if enabled || applies || err != nil {
			t.Fatalf("dev build: enabled=%v applies=%v err=%v", enabled, applies, err)
		}
		return
	}
	SetPlanTierResolver(fakeOrgResolver{
		scopes: map[string]OrgScope{
			"t-free":       {OrganizationID: "o1", Tier: "free"},
			"t-pro":        {OrganizationID: "o2", Tier: "pro"},
			"t-enterprise": {OrganizationID: "o3", Tier: "Enterprise"},
			"t-internal":   {OrganizationID: "o4", Tier: "free", Exempt: true},
		},
		errs: map[string]error{
			"t-orphan": billingidentity.ErrNoOrganization,
			"t-down":   errors.New("connection refused"),
		},
	})

	cases := map[string]bool{"t-free": false, "t-pro": false, "t-enterprise": true, "t-internal": true, "t-orphan": false}
	for tenant, want := range cases {
		enabled, applies, err := ManagedFeature(signedIn(tenant), "custom_dashboards")
		if err != nil || !applies || enabled != want {
			t.Fatalf("%s: enabled=%v applies=%v err=%v, want enabled=%v", tenant, enabled, applies, err, want)
		}
	}

	if _, _, err := ManagedFeature(signedIn("t-down"), "custom_dashboards"); !errors.Is(err, ErrPlanLookupUnavailable) {
		t.Fatalf("a failed lookup must say unavailable, got %v", err)
	}

	// A bare tenant id with no sign-in or key behind it gets nothing.
	bare := contextkeys.WithTenantAuthenticated(contextkeys.WithTenantID(context.Background(), "t-enterprise"))
	if enabled, applies, _ := ManagedFeature(bare, "custom_dashboards"); enabled || !applies {
		t.Fatalf("unverified tenant: enabled=%v applies=%v", enabled, applies)
	}
}

func TestManagedFeature_DoesNotApplyOffManagedGateways(t *testing.T) {
	SetManagedGateway(false)
	if _, applies, _ := ManagedFeature(signedIn("t"), "custom_dashboards"); applies {
		t.Fatal("the managed plan check applied on a self-hosted gateway")
	}
}
