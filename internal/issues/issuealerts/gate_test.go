package issuealerts

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/alerts"
	"github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	"github.com/everstacklabs/everstack/internal/billingidentity"
	"github.com/everstacklabs/everstack/internal/enterprise"
)

type fakeOrgs map[string]enterprise.OrgScope

func (f fakeOrgs) PlanTier(_ context.Context, tenantID string) (string, bool) {
	s, ok := f[tenantID]
	return s.Tier, ok
}

func (f fakeOrgs) ResolveOrgScope(_ context.Context, tenantID string) (enterprise.OrgScope, error) {
	switch tenantID {
	case "t-down":
		return enterprise.OrgScope{}, errors.New("connection refused")
	case "t-orphan":
		return enterprise.OrgScope{}, billingidentity.ErrNoOrganization
	}
	return f[tenantID], nil
}

// licensed is a self-hosted license that grants (or not) every feature.
type licensed struct {
	enterprise.LicenseMonitor
	grants bool
}

func (l licensed) IsFeatureEnabled(string) (bool, string) {
	if l.grants {
		return true, ""
	}
	return false, "not on this license"
}

func (l licensed) GetLicenseState() *enterprise.LicenseState {
	return &enterprise.LicenseState{Active: true, Status: "active"}
}

func gateFor(monitor enterprise.LicenseMonitor, edition string) alerts.TenantGate {
	return alerts.GateFromCheck(middleware.NewFeatureGateInterceptor(monitor, "alerts", "Alerts", edition).CheckWithPlan)
}

// The loop's per-tenant gate is the alerts RPC gate, run as the tenant: on a
// managed gateway the tenant's own Cloud plan decides (all Cloud plans have
// alerts), and a failed plan lookup skips the tenant; on a
// self-hosted gateway the license decides; dev builds allow everything.
func TestGateFromCheck_Editions(t *testing.T) {
	ctx := context.Background()
	if enterprise.IsDev() {
		// -tags dev: every gate is open.
		for _, tenant := range []string{"t-free", "t-pro"} {
			if ok, err := gateFor(nil, "ce")(ctx, tenant); !ok || err != nil {
				t.Fatalf("dev build: %s ok=%v err=%v", tenant, ok, err)
			}
		}
		return
	}

	t.Run("cloud", func(t *testing.T) {
		enterprise.SetManagedGateway(true)
		enterprise.SetPlanTierResolver(fakeOrgs{
			"t-free":     {OrganizationID: "o1", Tier: "free"},
			"t-basic":    {OrganizationID: "o2", Tier: "basic"},
			"t-pro":      {OrganizationID: "o3", Tier: "pro"},
			"t-ent":      {OrganizationID: "o4", Tier: "enterprise"},
			"t-internal": {OrganizationID: "o5", Tier: "free", Exempt: true},
		})
		t.Cleanup(func() { enterprise.SetManagedGateway(false); enterprise.SetPlanTierResolver(nil) })
		gate := gateFor(nil, "ee")
		for tenant, want := range map[string]bool{
			"t-free": true, "t-basic": true, "t-orphan": true,
			"t-pro": true, "t-ent": true, "t-internal": true,
		} {
			ok, err := gate(ctx, tenant)
			if err != nil || ok != want {
				t.Fatalf("%s: ok=%v err=%v, want %v", tenant, ok, err, want)
			}
		}
		if ok, err := gate(ctx, "t-down"); ok || err == nil {
			t.Fatalf("a failed plan lookup must skip with an error, got ok=%v err=%v", ok, err)
		}
		if ok, _ := gate(ctx, ""); ok {
			t.Fatal("an empty tenant passed")
		}
	})

	t.Run("self-hosted", func(t *testing.T) {
		enterprise.SetManagedGateway(false)
		for name, c := range map[string]struct {
			gate alerts.TenantGate
			want bool
		}{
			"community edition":            {gateFor(nil, "ce"), false},
			"enterprise build, licensed":   {gateFor(licensed{grants: true}, "ee"), true},
			"enterprise build, not on it":  {gateFor(licensed{grants: false}, "ee"), false},
			"dev edition (EVS dev builds)": {gateFor(nil, "dev"), true},
		} {
			ok, err := c.gate(ctx, "t-any")
			if err != nil || ok != c.want {
				t.Fatalf("%s: ok=%v err=%v, want %v", name, ok, err, c.want)
			}
		}
	})
}
