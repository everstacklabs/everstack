package ollama

import (
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/factory"
)

func init() {
	factory.Default.Register("ollama", func(in factory.AggregatedInput) (gw.Provider, error) {
		// Ollama is local and doesn't use API keys
		// Accept multi-key structure for consistency but don't use for auth

		baseURL := in.BaseURL
		if baseURL == "" {
			baseURL = "http://localhost:11434"
		}

		return NewProvider(Config{
			BaseURL:         baseURL,
			SupportedModels: normalizeModels(in.Models),
		}), nil
	})
}

func normalizeModels(ms []string) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, strings.ToLower(m))
	}
	return out
}
