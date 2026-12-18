package v1

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func TestEvaluationFeatureCatalogRespectsEdition(t *testing.T) {
	f := evaluationFeatures(func(key string) bool { return key == "evaluations" })
	if len(f) != 1 || f["evaluations"].GetName() != "Evaluations" {
		t.Fatalf("wrong feature catalog: %v", f)
	}
	if none := evaluationFeatures(func(string) bool { return false }); len(none) != 0 {
		t.Fatalf("advertised disabled features: %v", none)
	}
}

type evalPlanResolver struct{}

func (evalPlanResolver) PlanTier(_ context.Context, tenant string) (string, bool) {
	if tenant == "org" {
		return "free", true
	}
	return "", false
}

func TestEvaluationFeatureCatalogRequiresVerifiedTenant(t *testing.T) {
	if enterprise.IsDev() {
		t.Skip("development builds have no managed plan lookup")
	}
	enterprise.SetManagedGateway(true)
	enterprise.SetPlanTierResolver(evalPlanResolver{})
	t.Cleanup(func() { enterprise.SetManagedGateway(false); enterprise.SetPlanTierResolver(nil) })
	ctx := contextkeys.WithTenantID(context.Background(), "org")
	if features := managedEvaluationFeatures(ctx); len(features) > 0 {
		t.Fatalf("host scope disclosed tenant grants: %v", features)
	}
	ctx = contextkeys.WithTenantAuthenticated(ctx)
	if features := managedEvaluationFeatures(ctx); len(features) > 0 {
		t.Fatalf("no user or key principal: %v", features)
	}
	ctx = contextkeys.WithUserID(ctx, "signed-in")
	grants := managedEvaluationFeatures(ctx)
	if grants["evaluations"] == nil {
		t.Fatalf("missing free plan grant: %v", grants)
	}
	for _, key := range []string{"evaluations", "prompt_management"} {
		enabled, applies, err := enterprise.ManagedFeature(ctx, key)
		if !applies || err != nil || (grants[key] != nil) != enabled {
			t.Errorf("grant for %s inconsistent with plan: enabled=%v applies=%v err=%v", key, enabled, applies, err)
		}
	}
	enterprise.SetPlanTierResolver(nil)
	if features := managedEvaluationFeatures(ctx); len(features) != 0 {
		t.Fatalf("feature returned without plan: %v", features)
	}
}
