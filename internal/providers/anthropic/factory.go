package anthropic

import (
	"context"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/domain/provider_api_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/handlers/gateway/compact"
	"github.com/everstacklabs/everstack/internal/providers/billing"
	"github.com/everstacklabs/everstack/internal/providers/endpoint"
	"github.com/everstacklabs/everstack/internal/providers/factory"
	"github.com/everstacklabs/everstack/internal/providers/logging"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
	"github.com/everstacklabs/everstack/internal/providers/tracing"
	"github.com/everstacklabs/everstack/internal/services/api_key_selector"
)

func init() {
	factory.Default.Register("anthropic", func(in factory.AggregatedInput) (gw.Provider, error) {
		var apiKey string
		var selectedKeyID, selectedKeyName, selectedKeySource string

		// New path: Select from multiple keys
		if len(in.APIKeys) > 0 {
			// Convert factory.APIKeyInput to domain.ProviderAPIKey
			domainKeys := make([]*provider_api_keys.ProviderAPIKey, len(in.APIKeys))
			for i, k := range in.APIKeys {
				domainKeys[i] = &provider_api_keys.ProviderAPIKey{
					ID:           k.ID,
					KeyName:      k.KeyName,
					KeyEncrypted: k.KeyEncrypted,
					Weight:       k.Weight,
					IsActive:     k.IsActive,
					Source:       k.Source,
				}
			}

			selector := api_key_selector.New(ratelimit.GlobalMonitor)
			selectedKey, err := selector.SelectAPIKey(
				context.Background(),
				domainKeys,
				in.StickyKey,
				"anthropic",
			)
			if err != nil {
				// All keys rate-limited or unavailable, trigger provider fallback
				return nil, fmt.Errorf("no available Anthropic API keys: %w", err)
			}
			selectedKeyID = selectedKey.ID
			selectedKeyName = selectedKey.KeyName
			selectedKeySource = selectedKey.Source
			apiKey = selectedKey.KeyEncrypted
		} else {
			// Legacy path: Use single key
			apiKey = in.APIKey
		}

		cfg := Config{
			APIKey:  apiKey,
			BaseURL: in.BaseURL,
			Models:  normalizeModels(in.Models),
		}

		baseProvider := NewProvider(cfg)

		// Wrap with tracing middleware (innermost) - with cost calculation if catalog available
		tracedProvider := tracing.NewMiddlewareWithKey(billing.Wrap(baseProvider, in.BillingConfig(selectedKeyID)), in.CatalogCache, selectedKeyID, selectedKeyName, selectedKeySource)
		// Public model metrics count only calls to the official API.
		endpoint.Mark(tracedProvider, endpoint.Origin(in.BaseURL, endpoint.DefaultRule(DefaultSpec().BaseURL)))

		// Wrap with compact middleware (between tracing and logging)
		// so the logging layer sees the post-compaction view sent to
		// the provider, while tracing sees the actual provider call.
		// Disabled configs short-circuit cheaply; non-allowlist
		// providers also no-op.
		compacted := compact.NewMiddleware(tracedProvider, baseProvider.Name(), in.CompactConfig, compact.SummarizerResolver(in.SummarizerResolve))

		// Wrap with logging middleware (outermost)
		return logging.NewMiddleware(
			compacted,
			logging.SelectExtractor(baseProvider.Name()),
		), nil
	})
}

func normalizeModels(ms []string) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, strings.ToLower(m))
	}
	return out
}
