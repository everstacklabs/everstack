package v1

import (
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/providers/factory"
)

// bootstrapFromConfig builds providers and router from gateway.yaml config.
func (s *Server) bootstrapFromConfig() {
	reg := gw.NewRegistry()
	modelMap := map[string]string{}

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
				modelMap[strings.ToLower(model)] = provider
			}
			agg := aggregated[provider]
			if agg == nil {
				agg = &factory.AggregatedInput{Provider: provider}
				aggregated[provider] = agg
			}
			if agg.APIKey == "" && mc.APIKey != "" {
				agg.APIKey = mc.APIKey
			}
			if agg.BaseURL == "" && mc.BaseURL != "" {
				agg.BaseURL = mc.BaseURL
			}
			agg.Models = append(agg.Models, filtered...)
			agg.Raw = append(agg.Raw, mc)
		}
		for prov, in := range aggregated {
			if f, ok := factory.Default.Get(prov); ok {
				if p, err := f(*in); err == nil && p != nil {
					reg.Register(p)
				}
			}
		}
	}

	s.reg = reg
	s.router = gw.NewRouter(reg, modelMap)
}

func (s *Server) defaultModel() string {
	if s.cfg != nil && len(s.cfg.Models) > 0 && len(s.cfg.Models[0].Model) > 0 {
		return s.cfg.Models[0].Model[0]
	}
	return "gpt-4o-mini"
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

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
