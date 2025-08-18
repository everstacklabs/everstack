package gateway

import (
	"errors"
	"strings"
)

// ModelRoute describes how to route a model request to a provider.
type ModelRoute struct {
	ProviderName string
	ModelName    string
}

// Router resolves a provider from a model name and configuration.
type Router struct {
	registry *Registry
	// modelToProvider can be filled from gateway.yaml: model -> provider name
	modelToProvider map[string]string
}

func NewRouter(registry *Registry, modelToProvider map[string]string) *Router {
	return &Router{registry: registry, modelToProvider: modelToProvider}
}

// Resolve finds the provider and canonical model for the given requested model.
func (r *Router) Resolve(requestedModel string) (Provider, ModelRoute, error) {
	if requestedModel == "" {
		return nil, ModelRoute{}, errors.New("model is required")
	}

	// First, consult explicit mapping if present
	if r.modelToProvider != nil {
		if providerName, ok := r.modelToProvider[strings.ToLower(requestedModel)]; ok {
			if p, exists := r.registry.Get(providerName); exists {
				return p, ModelRoute{ProviderName: providerName, ModelName: requestedModel}, nil
			}
		}
	}

	// Otherwise, ask each provider if it supports the requested model
	for name, p := range r.registry.All() {
		if p.SupportsModel(requestedModel) {
			return p, ModelRoute{ProviderName: name, ModelName: requestedModel}, nil
		}
	}

	return nil, ModelRoute{}, errors.New("no provider found for model: " + requestedModel)
}
