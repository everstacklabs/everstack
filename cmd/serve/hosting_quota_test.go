package serve

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/enterprise"
)

type hostingScopeStub struct{}

func (hostingScopeStub) PlanTier(context.Context, string) (string, bool) { return "free", true }

func (hostingScopeStub) ResolveOrgScope(context.Context, string) (enterprise.OrgScope, error) {
	return enterprise.OrgScope{OrganizationID: "org-1", Tier: "free", Aliases: []string{"org-1", "inst-1"}}, nil
}

// Hosting quotas come from the organization plan only once that plan is
// enforced; in shadow (and self-hosted) hosting stays unlimited as before.
func TestManagedHostingQuotaFollowsTheEnforcedPlan(t *testing.T) {
	if enterprise.IsDev() {
		t.Skip("dev builds resolve everything unlimited")
	}
	if q, err := managedHostingQuota(context.Background(), "inst-1"); err != nil || q.MaxSites != -1 || q.MaxStorageBytes != -1 {
		t.Fatalf("self-hosted quota = %+v, %v; want unlimited", q, err)
	}

	enterprise.SetManagedGateway(true)
	enterprise.SetPlanTierResolver(hostingScopeStub{})
	enterprise.SetShadowEnforcement(true)
	t.Cleanup(func() {
		enterprise.SetManagedGateway(false)
		enterprise.SetPlanTierResolver(nil)
		enterprise.SetShadowEnforcement(true)
	})
	if q, _ := managedHostingQuota(context.Background(), "inst-1"); q.MaxSites != -1 {
		t.Fatalf("shadow quota = %+v, want unlimited", q)
	}

	enterprise.SetEnforcementPolicy(true, nil)
	q, err := managedHostingQuota(context.Background(), "inst-1")
	if err != nil || q.MaxSites != 3 || q.MaxStorageBytes != 524288000 || q.ScopeKey != "org:org-1" || len(q.ScopeTenantIDs) != 2 {
		t.Fatalf("enforced free quota = %+v, %v; want 3 sites, 500 MiB, organization scope", q, err)
	}
}
