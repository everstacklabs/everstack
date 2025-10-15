package config_sync

import (
	"fmt"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/domain/provider_config"
)

// LoadFromGatewayConfig converts gateway config models to provider configurations
func LoadFromGatewayConfig(cfg *validator.GatewayConfig) ([]*provider_config.Configuration, error) {
	if cfg == nil || cfg.Models == nil {
		return []*provider_config.Configuration{}, nil
	}

	// Group models by provider (existing logic from LoadFromYAML)
	providerModels := make(map[string]*provider_config.Configuration)

	for _, modelConfig := range cfg.Models {
		provider := modelConfig.Provider
		config, exists := providerModels[provider]
		if !exists {
			config = &provider_config.Configuration{
				ProviderName:    provider,
				APIKeyEncrypted: modelConfig.APIKey,
				APIKeySource:    "yaml",
				EnabledModels:   []string{},
				CustomSettings:  make(map[string]string),
				IsActive:        true,
			}
			providerModels[provider] = config
		}

		// Set API key if not already set
		if config.APIKeyEncrypted == "" && modelConfig.APIKey != "" {
			config.APIKeyEncrypted = modelConfig.APIKey
		}

		// Set base URL
		if modelConfig.BaseURL != "" {
			config.CustomBaseURL = &modelConfig.BaseURL
		}

		// Add models
		config.EnabledModels = append(config.EnabledModels, modelConfig.Model...)

		// Store custom settings including default flags
		if modelConfig.MaxTokens > 0 {
			config.CustomSettings["max_tokens"] = fmt.Sprintf("%d", modelConfig.MaxTokens)
		}
		if modelConfig.Default {
			config.CustomSettings["default"] = "true"
		}
		if modelConfig.DefaultAlias != "" {
			config.CustomSettings["default_alias"] = modelConfig.DefaultAlias
		}
	}

	// Convert map to slice
	result := make([]*provider_config.Configuration, 0, len(providerModels))
	for _, config := range providerModels {
		result = append(result, config)
	}

	return result, nil
}

// LoadFromYAML reads provider configurations from a gateway YAML file
func LoadFromYAML(configPath string) ([]*provider_config.Configuration, error) {
	// Load the config file
	cfg, err := validator.LoadConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	if cfg.Gateway == nil || len(cfg.Gateway.Models) == 0 {
		// No models configured, return empty slice
		return []*provider_config.Configuration{}, nil
	}

	// Group models by provider
	providerModels := make(map[string]*provider_config.Configuration)

	for _, modelConfig := range cfg.Gateway.Models {
		provider := modelConfig.Provider

		// Get or create configuration for this provider
		config, exists := providerModels[provider]
		if !exists {
			// Store API keys as plaintext (no encryption for now)
			config = &provider_config.Configuration{
				ProviderName:    provider,
				APIKeyEncrypted: modelConfig.APIKey, // Actually plaintext, field name is legacy
				APIKeySource:    "yaml",
				EnabledModels:   []string{},
				CustomSettings:  make(map[string]string),
				IsActive:        true,
			}
			providerModels[provider] = config
		}

		// Set API key if not already set
		if config.APIKeyEncrypted == "" && modelConfig.APIKey != "" {
			config.APIKeyEncrypted = modelConfig.APIKey
		}

		// Set custom base URL if provided
		if modelConfig.BaseURL != "" {
			config.CustomBaseURL = &modelConfig.BaseURL
		}

		// Add models from this config entry
		config.EnabledModels = append(config.EnabledModels, modelConfig.Model...)

		// Store custom settings
		if modelConfig.MaxTokens > 0 {
			config.CustomSettings["max_tokens"] = fmt.Sprintf("%d", modelConfig.MaxTokens)
		}
		if modelConfig.Default {
			config.CustomSettings["default"] = "true"
		}
		if modelConfig.DefaultAlias != "" {
			config.CustomSettings["default_alias"] = modelConfig.DefaultAlias
		}
		if modelConfig.Temperature > 0 {
			config.CustomSettings["temperature"] = fmt.Sprintf("%f", modelConfig.Temperature)
		}
		if modelConfig.TopP > 0 {
			config.CustomSettings["top_p"] = fmt.Sprintf("%f", modelConfig.TopP)
		}
	}

	// Convert map to slice
	configs := make([]*provider_config.Configuration, 0, len(providerModels))
	for _, config := range providerModels {
		configs = append(configs, config)
	}

	return configs, nil
}

// GetYAMLModifiedTime returns the last modification time of the YAML file
func GetYAMLModifiedTime(configPath string) (int64, error) {
	// This would check the file's mtime
	// For now, return 0 to indicate we should implement this
	return 0, fmt.Errorf("not implemented yet - need to check file mtime")
}
