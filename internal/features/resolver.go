package features

import (
	validator "github.com/everstacklabs/everstack/cmd/config/gateway/validator"
)

// YAMLOverlapChecker checks if a feature's YAML infrastructure toggle is enabled.
// For features that exist in both the manifest (authorization) and YAML config (capability),
// a feature is available only if BOTH allow it.
type YAMLOverlapChecker func(cfg *validator.FeaturesConfig) bool

// yamlOverlapMap maps manifest feature keys to YAML config checkers.
// Most features have no YAML counterpart, so they default to true (always available
// if the manifest says so). Features listed here require BOTH the manifest AND
// the YAML config to allow them.
var yamlOverlapMap = map[string]YAMLOverlapChecker{
	"semantic_cache": func(f *validator.FeaturesConfig) bool {
		return f.Gateway.EnableSemanticCache
	},
	"rate_limiting": func(f *validator.FeaturesConfig) bool {
		// Rate limiting is always infrastructure-available; license controls access
		return true
	},
}

// ResolveWithYAML takes manifest-resolved features and filters them against YAML
// infrastructure config. A feature is available only if BOTH the manifest allows it
// AND the YAML infrastructure toggle is on (for features that have a YAML counterpart).
func ResolveWithYAML(resolved map[string]*ResolvedFeature, yamlCfg *validator.FeaturesConfig) map[string]*ResolvedFeature {
	if yamlCfg == nil {
		return resolved
	}

	result := make(map[string]*ResolvedFeature, len(resolved))
	for key, feat := range resolved {
		checker, hasYAML := yamlOverlapMap[key]
		if hasYAML && !checker(yamlCfg) {
			// YAML says infrastructure is not configured — skip this feature
			continue
		}
		result[key] = feat
	}
	return result
}
