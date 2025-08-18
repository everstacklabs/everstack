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
	// modelRoutes maps lower-cased public model alias to explicit route
	modelRoutes map[string]ModelRoute
	// fallbacks maps alias -> ordered fallback routes
	fallbacks map[string][]ModelRoute
}

func NewRouter(registry *Registry, modelToProvider map[string]string) *Router {
	return &Router{registry: registry, modelToProvider: modelToProvider}
}

// SetModelRoutes configures explicit model routes (alias -> route).
func (r *Router) SetModelRoutes(routes map[string]ModelRoute) { r.modelRoutes = routes }

// SetFallbacks configures ordered fallback routes per alias.
func (r *Router) SetFallbacks(fb map[string][]ModelRoute) { r.fallbacks = fb }

// FallbacksFor returns fallback routes for a public alias, if any.
func (r *Router) FallbacksFor(alias string) []ModelRoute {
	if r.fallbacks == nil {
		return nil
	}
	return r.fallbacks[strings.ToLower(alias)]
}

// ProviderForRoute returns the provider instance for a given route.
func (r *Router) ProviderForRoute(route ModelRoute) (Provider, bool) {
	return r.registry.Get(route.ProviderName)
}

// Resolve finds the provider and canonical model for the given requested model.
func (r *Router) Resolve(requestedModel string) (Provider, ModelRoute, error) {
	if requestedModel == "" {
		return nil, ModelRoute{}, errors.New("model is required")
	}

	// Explicit route map takes precedence
	if r.modelRoutes != nil {
		if route, ok := r.modelRoutes[strings.ToLower(requestedModel)]; ok {
			if p, exists := r.registry.Get(route.ProviderName); exists {
				return p, route, nil
			}
		}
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
