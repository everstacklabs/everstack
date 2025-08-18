package openai

import (
	"fmt"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/factory"
)

// Register the OpenAI provider factory into the global registry.
func init() {
	factory.Default.Register("openai", func(in factory.AggregatedInput) (gw.Provider, error) {
		if strings.TrimSpace(in.APIKey) == "" {
			return nil, fmt.Errorf("openai api key not provided")
		}
		base := in.BaseURL
		if base == "" {
			base = DefaultSpec().BaseURL
		}
		return NewProvider(Config{
			APIKey:          in.APIKey,
			BaseURL:         base,
			SupportedModels: dedupeLower(in.Models),
		}), nil
	})
}

func dedupeLower(models []string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(models))
	for _, m := range models {
		mm := strings.ToLower(m)
		if _, ok := seen[mm]; ok {
			continue
		}
		seen[mm] = struct{}{}
		out = append(out, m)
	}
	return out
}
