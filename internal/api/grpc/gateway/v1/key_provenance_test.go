package v1

import (
	"context"
	"testing"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"

	"github.com/everstacklabs/everstack/internal/domain/provider_api_keys"
	"github.com/everstacklabs/everstack/internal/domain/provider_config"
)

// The served key's Source label is derived from row ownership when the tenant
// bundle is built, so a customer's own key can never read as platform because
// of how its row was labelled, and a platform row never reads as BYOK.
func TestServedKeyInputsDeriveBillingSourceFromOwnership(t *testing.T) {
	tenant := "org-123"
	tenantCfg := &provider_config.Configuration{ID: "cfg-tenant", OrganizationID: &tenant, ProviderName: "openai"}
	platformCfg := &provider_config.Configuration{ID: "cfg-platform", OrganizationID: nil, ProviderName: "openai"}

	// Exactly the rows HandleConfigureProvider writes: an unnamed key becomes a
	// "Config API Key" with source='config'; a named key is source='manual'.
	unnamedTenantKey := &provider_api_keys.ProviderAPIKey{ID: "k-unnamed", KeyName: "Config API Key", KeyEncrypted: "sk-tenant-1", Weight: 1, IsActive: true, Source: "config"}
	namedTenantKey := &provider_api_keys.ProviderAPIKey{ID: "k-named", KeyName: "prod", KeyEncrypted: "sk-tenant-2", Weight: 2, IsActive: true, Source: "manual"}
	inactiveTenantKey := &provider_api_keys.ProviderAPIKey{ID: "k-off", KeyName: "old", KeyEncrypted: "sk-tenant-3", Weight: 1, IsActive: false, Source: "manual"}
	platformKey := &provider_api_keys.ProviderAPIKey{ID: "k-platform", KeyName: "Config API Key", KeyEncrypted: "sk-platform", Weight: 1, IsActive: true, Source: "config"}

	t.Run("tenant-owned rows are BYOK regardless of label", func(t *testing.T) {
		inputs := servedKeyInputs(tenantCfg, []*provider_api_keys.ProviderAPIKey{unnamedTenantKey, namedTenantKey, inactiveTenantKey})
		if len(inputs) != 2 {
			t.Fatalf("want 2 active inputs, got %d", len(inputs))
		}
		for _, in := range inputs {
			if in.Source != provider_api_keys.SourceBYOK {
				t.Fatalf("key %s: Source = %q, want %q", in.ID, in.Source, provider_api_keys.SourceBYOK)
			}
		}
		// Everything else is carried through unchanged.
		if inputs[0].ID != "k-unnamed" || inputs[0].KeyName != "Config API Key" || inputs[0].KeyEncrypted != "sk-tenant-1" || inputs[0].Weight != 1 || !inputs[0].IsActive {
			t.Fatalf("unnamed key fields not carried through: %+v", inputs[0])
		}
		if inputs[1].ID != "k-named" || inputs[1].Weight != 2 {
			t.Fatalf("named key fields not carried through: %+v", inputs[1])
		}
	})

	t.Run("platform-owned rows keep the platform label", func(t *testing.T) {
		inputs := servedKeyInputs(platformCfg, []*provider_api_keys.ProviderAPIKey{platformKey})
		if len(inputs) != 1 || inputs[0].Source != provider_api_keys.SourcePlatform {
			t.Fatalf("platform key inputs = %+v, want one %q", inputs, provider_api_keys.SourcePlatform)
		}
	})

	t.Run("nil config is treated as platform-owned", func(t *testing.T) {
		inputs := servedKeyInputs(nil, []*provider_api_keys.ProviderAPIKey{platformKey})
		if len(inputs) != 1 || inputs[0].Source != provider_api_keys.SourcePlatform {
			t.Fatalf("nil-config inputs = %+v", inputs)
		}
	})

	// A NULL-owned row labelled "manual" is still the platform's key: the
	// label must never make platform spend read as BYOK (the under-billing
	// gap in the previous BillingSource, which returned the label).
	t.Run("platform-owned rows labelled manual are still platform", func(t *testing.T) {
		manualPlatform := &provider_api_keys.ProviderAPIKey{ID: "k-platform-manual", KeyName: "ops", KeyEncrypted: "sk-platform-2", Weight: 1, IsActive: true, Source: "manual"}
		inputs := servedKeyInputs(platformCfg, []*provider_api_keys.ProviderAPIKey{manualPlatform})
		if len(inputs) != 1 || inputs[0].Source != provider_api_keys.SourcePlatform {
			t.Fatalf("manual-labelled platform key inputs = %+v, want %q", inputs, provider_api_keys.SourcePlatform)
		}
	})
}
