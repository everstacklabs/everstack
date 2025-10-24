package factory

import (
	"strings"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/services/catalog"
)

// AggregatedInput is the combined configuration for a provider derived from
// gateway.yaml entries. The factory should fill in defaults as needed and
// return a configured gw.Provider.
type AggregatedInput struct {
	Provider     string
	APIKey       string        // Legacy: single key
	APIKeys      []APIKeyInput // New: multiple keys from DB or YAML
	BaseURL      string
	Models       []string
	StickyKey    string         // For sticky-hash key selection
	CatalogCache *catalog.Cache // Model catalog for cost calculation
	// Original model blocks for advanced use (optional)
	Raw []validator.ModelConfig
}

// APIKeyInput represents a single API key for provider initialization
// This is a simplified version of domain.ProviderAPIKey for factory use
type APIKeyInput struct {
	ID           string
	KeyName      string
	KeyEncrypted string
	Weight       int
	IsActive     bool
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
