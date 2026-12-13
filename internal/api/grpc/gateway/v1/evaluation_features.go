package v1

import (
	"context"

	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// Only advertise the features for this section when the same plan source
// that authorizes the service enables them. The dashboard can then use the
// normal feature catalog even when there is no remote license monitor.
func evaluationFeatures(enabled func(string) bool) map[string]*gatewaypb.FeatureRelease {
	var features map[string]*gatewaypb.FeatureRelease
	for key, name := range map[string]string{"evaluations": "Evaluations", "prompt_management": "Prompt Management"} {
		if !enabled(key) {
			continue
		}
		if features == nil {
			features = make(map[string]*gatewaypb.FeatureRelease)
		}
		features[key] = &gatewaypb.FeatureRelease{Name: name, Status: "released", Categories: []string{"dashboard"}}
	}
	return features
}

// Host routing alone is not authority to disclose a tenant's entitlements.
// Never substitute the gateway's process-wide license for a Cloud plan.
func managedEvaluationFeatures(ctx context.Context) map[string]*gatewaypb.FeatureRelease {
	if !contextkeys.HasVerifiedTenantPrincipal(ctx) {
		return nil
	}
	return evaluationFeatures(func(key string) bool {
		enabled, applies, err := enterprise.ManagedFeature(ctx, key)
		return applies && err == nil && enabled
	})
}
