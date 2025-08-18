package anthropic

import (
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/factory"
)

func init() {
	factory.Default.Register("anthropic", func(in factory.AggregatedInput) (gw.Provider, error) {
		cfg := Config{
			APIKey:  in.APIKey,
			BaseURL: in.BaseURL,
			Models:  normalizeModels(in.Models),
		}
		return NewProvider(cfg), nil
	})
}

func normalizeModels(ms []string) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, strings.ToLower(m))
	}
	return out
}
