package v1

import (
	"os"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/providers/factory"
)

// bootstrapFromConfig builds providers and router from gateway.yaml config.
func (s *Server) bootstrapFromConfig() {
	reg := gw.NewRegistry()
	modelMap := map[string]string{}
	modelRoutes := map[string]gw.ModelRoute{}

	// Load whitelisted models from defaults and build provider->allowed set
	defaults, err := validator.LoadDefaultConfigs()
	var allowed map[string]map[string]struct{}
	if err == nil {
		if wl, e := validator.ParseModelsDefaults(defaults.Models); e == nil {
			allowed = make(map[string]map[string]struct{}, len(wl.Providers))
			for prov, pc := range wl.Providers {
				set := make(map[string]struct{}, len(pc.Models))
				for _, m := range pc.Models {
					set[strings.ToLower(m.Name)] = struct{}{}
				}
				allowed[strings.ToLower(prov)] = set
			}
		}
	}

	if s.cfg != nil {
		aggregated := make(map[string]*factory.AggregatedInput)
		for _, mc := range s.cfg.Models {
			provider := strings.ToLower(mc.Provider)
			// Filter models using whitelist if available
			var filtered []string
			for _, model := range mc.Model {
				if allowed == nil {
					filtered = append(filtered, model)
					continue
				}
				if set, ok := allowed[provider]; ok {
					if _, ok := set[strings.ToLower(model)]; ok {
						filtered = append(filtered, model)
					}
				}
			}
			if len(filtered) == 0 {
				continue
			}
			for _, model := range filtered {
				alias := strings.ToLower(model)
				modelMap[alias] = provider
				modelRoutes[alias] = gw.ModelRoute{ProviderName: provider, ModelName: model}
			}

			agg := aggregated[provider]
			if agg == nil {
				agg = &factory.AggregatedInput{Provider: provider}
				aggregated[provider] = agg
			}

			// Handle multiple API keys from YAML
			if len(mc.APIKeys) > 0 && len(agg.APIKeys) == 0 {
				agg.APIKeys = make([]factory.APIKeyInput, len(mc.APIKeys))
				for i, yamlKey := range mc.APIKeys {
					key := yamlKey.Key
					// Expand env vars if needed
					if strings.Contains(key, "${") {
						key = os.ExpandEnv(key)
					}
					agg.APIKeys[i] = factory.APIKeyInput{
						ID:           provider + "-key-" + strings.ToLower(yamlKey.Name), // Generate temp ID
						KeyName:      yamlKey.Name,
						KeyEncrypted: key,
						Weight:       yamlKey.Weight,
						IsActive:     true,
					}
				}
			} else {
				// Fallback to legacy single key
				if agg.APIKey == "" && mc.APIKey != "" {
					key := mc.APIKey
					if strings.Contains(key, "${") {
						key = os.ExpandEnv(key)
					}
					agg.APIKey = key
				}
			}

			if agg.BaseURL == "" && mc.BaseURL != "" {
				agg.BaseURL = mc.BaseURL
			}
			agg.Models = append(agg.Models, filtered...)
			agg.Raw = append(agg.Raw, mc)
		}

		// Extract sticky key from context for consistent API key selection
		ctx := s.ctx
		stickyKey := s.hashKeyFromContext(ctx)

		for prov, in := range aggregated {
			in.StickyKey = stickyKey // Set sticky key for each provider
			if f, ok := factory.Default.Get(prov); ok {
				if p, err := f(*in); err == nil && p != nil {
					reg.Register(p)
				}
			}
		}
	}

	s.reg = reg
	s.router = gw.NewRouter(reg, modelMap)
	// Provide explicit alias -> route mapping to enable strict multi-model resolution and suggestions
	s.router.SetModelRoutes(modelRoutes)
}

func (s *Server) samplingForModel(model string) gw.SamplingParams {
	var out gw.SamplingParams
	if s.cfg == nil {
		return out
	}
	for _, mc := range s.cfg.Models {
		for _, m := range mc.Model {
			if strings.EqualFold(m, model) {
				out.Temperature = mc.Temperature
				out.TopP = mc.TopP
				out.MaxTokens = mc.MaxTokens
				out.Stop = mc.Stop
				return out
			}
		}
	}
	return out
}
