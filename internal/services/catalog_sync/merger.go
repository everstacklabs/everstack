package catalog_sync

import (
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
)

// Merger handles merging embedded and remote catalogs
type Merger struct {
	embeddedModels    *validator.ModelsConfig
	embeddedProviders map[string]interface{}
}

// NewMerger creates a new catalog merger
func NewMerger(embeddedModels *validator.ModelsConfig, embeddedProviders map[string]interface{}) *Merger {
	return &Merger{
		embeddedModels:    embeddedModels,
		embeddedProviders: embeddedProviders,
	}
}

// MergeResult represents the result of merging catalogs
type MergeResult struct {
	Models           *validator.ModelsConfig
	Providers        map[string]interface{}
	NewModels        []string
	NewProviders     []string
	UpdatedModels    []string
	DeprecatedModels []string
}

// MergeCatalogs merges embedded and remote catalogs
func (m *Merger) MergeCatalogs(remoteFiles *CatalogFiles) (*MergeResult, error) {
	result := &MergeResult{
		NewModels:        []string{},
		NewProviders:     []string{},
		UpdatedModels:    []string{},
		DeprecatedModels: []string{},
	}

	// Parse remote models
	remoteModels, err := validator.ParseModelsDefaults(remoteFiles.Models)
	if err != nil {
		return nil, fmt.Errorf("failed to parse remote models: %w", err)
	}

	// Start with embedded models as base, or create empty if nil
	if m.embeddedModels != nil {
		result.Models = m.embeddedModels
	} else {
		result.Models = &validator.ModelsConfig{
			Providers: make(map[string]validator.ProviderConfig),
		}
	}

	// Merge remote models into embedded
	if err := m.mergeModels(result.Models, remoteModels); err != nil {
		return nil, fmt.Errorf("failed to merge models: %w", err)
	}

	// Detect new models
	result.NewModels = m.detectNewModels(remoteModels)

	// Parse remote providers
	var remoteProviders map[string]interface{}
	if len(remoteFiles.Providers) > 0 {
		if err := validator.LoadYAMLIntoStruct(remoteFiles.Providers, &remoteProviders); err != nil {
			return nil, fmt.Errorf("failed to parse remote providers: %w", err)
		}
	}

	// Merge providers - start with embedded as base, then add/update from remote
	result.Providers = make(map[string]interface{})

	// Handle case where YAML has top-level "providers" key
	embeddedProvidersMap := m.embeddedProviders
	if providersKey, ok := m.embeddedProviders["providers"].(map[string]interface{}); ok {
		// Embedded has "providers" key, use it directly
		result.Providers["providers"] = make(map[string]interface{})
		for k, v := range providersKey {
			result.Providers["providers"].(map[string]interface{})[k] = v
		}
	} else {
		// No "providers" key, copy directly
		for k, v := range embeddedProvidersMap {
			result.Providers[k] = v
		}
	}

	// Merge remote providers
	if remoteProvidersKey, ok := remoteProviders["providers"].(map[string]interface{}); ok {
		// Remote has "providers" key
		if _, hasProvidersKey := result.Providers["providers"]; !hasProvidersKey {
			result.Providers["providers"] = make(map[string]interface{})
		}
		for k, v := range remoteProvidersKey {
			result.Providers["providers"].(map[string]interface{})[k] = v
		}
	} else {
		// No "providers" key, copy directly
		for k, v := range remoteProviders {
			result.Providers[k] = v
		}
	}

	// Detect new providers
	result.NewProviders = m.detectNewProviders(remoteProviders)

	return result, nil
}

// mergeModels merges remote models into embedded models
func (m *Merger) mergeModels(embedded, remote *validator.ModelsConfig) error {
	// Initialize Providers map if nil (happens when embedded is empty)
	if embedded.Providers == nil {
		embedded.Providers = make(map[string]validator.ProviderConfig)
	}

	// For each provider in remote
	for providerName, remoteProvider := range remote.Providers {
		// Check if provider exists in embedded
		if embeddedProvider, exists := embedded.Providers[providerName]; exists {
			// Merge models for existing provider
			m.mergeProviderModels(&embeddedProvider, &remoteProvider)
			embedded.Providers[providerName] = embeddedProvider
		} else {
			// Add new provider
			embedded.Providers[providerName] = remoteProvider
		}
	}

	return nil
}

// mergeProviderModels merges models for a specific provider
func (m *Merger) mergeProviderModels(embedded, remote *validator.ProviderConfig) {
	// Create a map of existing models for quick lookup
	existingModels := make(map[string]bool)
	for _, model := range embedded.Models {
		existingModels[model.Name] = true
	}

	// Add new models from remote
	for _, remoteModel := range remote.Models {
		if !existingModels[remoteModel.Name] {
			embedded.Models = append(embedded.Models, remoteModel)
		}
	}
}

// detectNewModels detects models that are new (not in embedded)
func (m *Merger) detectNewModels(remote *validator.ModelsConfig) []string {
	var newModels []string

	// Create a map of embedded models for quick lookup
	embeddedModels := make(map[string]bool)
	if m.embeddedModels != nil && m.embeddedModels.Providers != nil {
		for _, provider := range m.embeddedModels.Providers {
			for _, model := range provider.Models {
				embeddedModels[model.Name] = true
			}
		}
	}

	// Check remote models against embedded
	if remote != nil && remote.Providers != nil {
		for _, provider := range remote.Providers {
			for _, model := range provider.Models {
				if !embeddedModels[model.Name] {
					newModels = append(newModels, model.Name)
				}
			}
		}
	}

	return newModels
}

// detectNewProviders detects providers that are new (not in embedded)
func (m *Merger) detectNewProviders(remote map[string]interface{}) []string {
	var newProviders []string

	// Extract embedded providers map (handle "providers" key if present)
	embeddedProvidersMap := m.embeddedProviders
	if m.embeddedProviders != nil {
		if providersKey, ok := m.embeddedProviders["providers"].(map[string]interface{}); ok {
			embeddedProvidersMap = providersKey
		}
	}

	// Extract remote providers map (handle "providers" key if present)
	remoteProvidersMap := remote
	if remote != nil {
		if providersKey, ok := remote["providers"].(map[string]interface{}); ok {
			remoteProvidersMap = providersKey
		}
	}

	// Create a map of embedded providers for quick lookup
	embeddedProviders := make(map[string]bool)
	if embeddedProvidersMap != nil {
		for providerName := range embeddedProvidersMap {
			embeddedProviders[strings.ToLower(providerName)] = true
		}
	}

	// Check remote providers against embedded
	if remoteProvidersMap != nil {
		for providerName := range remoteProvidersMap {
			if !embeddedProviders[strings.ToLower(providerName)] {
				newProviders = append(newProviders, providerName)
			}
		}
	}

	return newProviders
}

// Helper function to get keys from a map
// func getKeys(m map[string]interface{}) []string {
// 	keys := make([]string, 0, len(m))
// 	for k := range m {
// 		keys = append(keys, k)
// 	}
// 	return keys
// }
