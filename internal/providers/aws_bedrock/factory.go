package aws_bedrock

import (
	"context"
	"os"
	"regexp"
	"strings"

	"github.com/everstacklabs/everstack/internal/domain/provider_api_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/billing"
	"github.com/everstacklabs/everstack/internal/providers/endpoint"
	"github.com/everstacklabs/everstack/internal/providers/factory"
	"github.com/everstacklabs/everstack/internal/providers/logging"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
	"github.com/everstacklabs/everstack/internal/providers/tracing"
	"github.com/everstacklabs/everstack/internal/services/api_key_selector"
)

var bareRegion = regexp.MustCompile(`^[a-z]{2}(-gov)?-[a-z]+-[0-9]$`)

func init() {
	factory.Default.Register("aws-bedrock", func(in factory.AggregatedInput) (gw.Provider, error) {
		key := factory.APIKeyInput{KeyEncrypted: in.APIKey}
		if len(in.APIKeys) > 0 {
			keys := make([]*provider_api_keys.ProviderAPIKey, 0, len(in.APIKeys))
			for _, row := range in.APIKeys {
				keys = append(keys, &provider_api_keys.ProviderAPIKey{ID: row.ID, KeyName: row.KeyName, KeyEncrypted: row.KeyEncrypted, Weight: row.Weight, IsActive: row.IsActive, Source: row.Source})
			}
			selected, err := api_key_selector.New(ratelimit.GlobalMonitor).SelectAPIKey(context.Background(), keys, in.StickyKey, "aws-bedrock")
			if err != nil {
				return nil, err
			}
			key = factory.APIKeyInput{ID: selected.ID, KeyName: selected.KeyName, KeyEncrypted: selected.KeyEncrypted, Source: selected.Source}
		}
		if strings.TrimSpace(key.KeyEncrypted) == "" && (in.TenantOwned || len(in.APIKeys) > 0 || in.APIKey != "") {
			return nil, &gw.ProviderConfigError{Provider: "aws-bedrock", Message: "Bedrock credentials are missing for the selected provider configuration"}
		}
		region := resolveRegion(in.BaseURL)
		baseProvider, err := NewProvider(Config{
			Region: region, BaseURL: strings.ReplaceAll(strings.TrimSpace(in.BaseURL), "{region}", region),
			Credential: key.KeyEncrypted, SupportedModels: normalizeModels(in.Models),
		})
		if err != nil {
			return nil, err
		}
		tracedProvider := tracing.NewMiddlewareWithKey(billing.Wrap(baseProvider, in.BillingConfig(key.ID)), in.CatalogCache, key.ID, key.KeyName, key.Source)
		// Public model metrics count only calls to the official API. A bare
		// region ("us-east-1") addresses the official runtime too.
		origin := endpoint.Origin(in.BaseURL, endpoint.Bedrock)
		if bareRegion.MatchString(strings.TrimSpace(in.BaseURL)) {
			origin = tracing.EndpointOfficial
		}
		endpoint.Mark(tracedProvider, origin)

		return logging.NewMiddleware(
			tracedProvider,
			logging.SelectExtractor(baseProvider.Name()),
		), nil
	})
}

func resolveRegion(baseURL string) string {
	host := strings.TrimSpace(baseURL)
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.Split(host, "/")[0]
	parts := strings.Split(host, ".")
	for i, part := range parts {
		if part == "bedrock-runtime" && i+1 < len(parts) && parts[i+1] != "{region}" {
			return parts[i+1]
		}
	}
	if region := strings.TrimSpace(os.Getenv("AWS_REGION")); region != "" {
		return region
	}
	if region := strings.TrimSpace(os.Getenv("AWS_DEFAULT_REGION")); region != "" {
		return region
	}
	return "us-east-1"
}

func normalizeModels(ms []string) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, strings.ToLower(m))
	}
	return out
}
