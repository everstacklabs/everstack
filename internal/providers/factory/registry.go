package factory

import (
	"strings"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// AggregatedInput is the combined configuration for a provider derived from
// gateway.yaml entries. The factory should fill in defaults as needed and
// return a configured gw.Provider.
type AggregatedInput struct {
	Provider string
	APIKey   string
	BaseURL  string
	Models   []string
	// Original model blocks for advanced use (optional)
	Raw []validator.ModelConfig
}

type ProviderFactory func(in AggregatedInput) (gw.Provider, error)

type Registry struct {
	factories map[string]ProviderFactory
}

func NewRegistry() *Registry { return &Registry{factories: make(map[string]ProviderFactory)} }

func (r *Registry) Register(name string, f ProviderFactory) { r.factories[strings.ToLower(name)] = f }

func (r *Registry) Get(name string) (ProviderFactory, bool) {
	f, ok := r.factories[strings.ToLower(name)]
	return f, ok
}

// Default global registry to be populated by providers in their init().
var Default = NewRegistry()
