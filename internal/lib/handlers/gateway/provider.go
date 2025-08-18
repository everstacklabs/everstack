package gateway

import "context"

// ChatProvider defines chat completion capabilities (unary and streaming).
type ChatProvider interface {
	Chat(ctx context.Context, request ChatCompletionRequest) (ChatCompletionResponse, error)
	ChatStream(ctx context.Context, request ChatCompletionRequest, onChunk func(ChatResponseChunk) error) error
}

// EmbeddingsProvider defines embedding generation capability.
type EmbeddingsProvider interface {
	Embed(ctx context.Context, request EmbeddingsRequest) (EmbeddingsResponse, error)
}

// Provider is a unified interface a connector can implement. Implementers can
// return an error for unsupported methods.
type Provider interface {
	Name() string
	SupportsModel(model string) bool

	ChatProvider
	EmbeddingsProvider
}

// Registry holds available providers keyed by provider name.
type Registry struct {
	byName map[string]Provider
}

func NewRegistry() *Registry { return &Registry{byName: make(map[string]Provider)} }

// Register adds or replaces a provider under its Name().
func (r *Registry) Register(provider Provider) {
	if r.byName == nil {
		r.byName = make(map[string]Provider)
	}
	r.byName[provider.Name()] = provider
}

// Get returns a provider by its canonical name.
func (r *Registry) Get(name string) (Provider, bool) {
	p, ok := r.byName[name]
	return p, ok
}

// All returns all registered providers.
func (r *Registry) All() map[string]Provider { return r.byName }
