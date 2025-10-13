package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/everstacklabs/everstack/internal/commands/provider"
	"github.com/everstacklabs/everstack/internal/domain/provider_api_keys"
	"github.com/everstacklabs/everstack/internal/domain/provider_config"
	"github.com/everstacklabs/everstack/internal/events"
	providerEvents "github.com/everstacklabs/everstack/internal/events/provider"
)

// Handler handles provider-related commands
type Handler struct {
	repo       *provider_config.Repository
	apiKeyRepo provider_api_keys.Repository
	eventBus   events.Bus
}

// NewHandler creates a new provider command handler
func NewHandler(
	repo *provider_config.Repository,
	apiKeyRepo provider_api_keys.Repository,
	eventBus events.Bus,
) *Handler {
	return &Handler{
		repo:       repo,
		apiKeyRepo: apiKeyRepo,
		eventBus:   eventBus,
	}
}

// HandleConfigureProvider handles the configure provider command
func (h *Handler) HandleConfigureProvider(ctx context.Context, cmd provider.ConfigureProviderCommand) (*provider_config.Configuration, error) {
	// Validate command
	if cmd.ProviderName == "" {
		return nil, fmt.Errorf("provider_name is required")
	}

	// Get existing configuration (if any)
	existingConfig, err := h.repo.Get(ctx, cmd.ProviderName)
	if err != nil && !isNotFoundError(err) {
		return nil, fmt.Errorf("failed to get existing configuration: %w", err)
	}

	// Determine API key to use
	var encryptedKey string
	if cmd.APIKey != "" {
		// TODO: Encrypt API key before storing
		encryptedKey = cmd.APIKey
	} else if existingConfig != nil {
		encryptedKey = existingConfig.APIKeyEncrypted
	} else {
		return nil, fmt.Errorf("api_key is required for initial configuration")
	}

	// If this provider is being set as default, unset all other defaults
	if cmd.CustomSettings != nil && cmd.CustomSettings["default"] == "true" {
		if err := h.unsetAllDefaultProviders(ctx); err != nil {
			return nil, fmt.Errorf("failed to unset other default providers: %w", err)
		}
	}

	// Create or update configuration
	config := &provider_config.Configuration{
		ProviderName:    cmd.ProviderName,
		APIKeyEncrypted: encryptedKey,
		EnabledModels:   cmd.EnabledModels,
		CustomBaseURL:   cmd.CustomBaseURL,
		CustomSettings:  cmd.CustomSettings,
		IsActive:        true,
	}

	if existingConfig != nil {
		config.ID = existingConfig.ID
	} else {
		config.ID = uuid.New().String()
	}

	if err := h.repo.Upsert(ctx, config); err != nil {
		return nil, fmt.Errorf("failed to save configuration: %w", err)
	}

	// Emit event
	event := providerEvents.ProviderConfiguredEvent{
		ProviderName:   config.ProviderName,
		ConfigID:       config.ID,
		EnabledModels:  config.EnabledModels,
		CustomBaseURL:  config.CustomBaseURL,
		CustomSettings: config.CustomSettings,
		UserID:         cmd.UserID,
		TraceID:        cmd.TraceID,
		Timestamp:      time.Now(),
	}

	if h.eventBus != nil {
		if err := h.eventBus.Publish(ctx, event); err != nil {
			// Log error but don't fail the command
			fmt.Printf("failed to publish ProviderConfiguredEvent: %v\n", err)
		}
	}

	return config, nil
}

// HandleAddProviderAPIKey handles the add provider API key command
func (h *Handler) HandleAddProviderAPIKey(ctx context.Context, cmd provider.AddProviderAPIKeyCommand) (*provider_api_keys.ProviderAPIKey, error) {
	// Validate command
	if cmd.ProviderConfigID == "" {
		return nil, fmt.Errorf("provider_config_id is required")
	}
	if cmd.KeyName == "" {
		return nil, fmt.Errorf("key_name is required")
	}
	if cmd.APIKey == "" {
		return nil, fmt.Errorf("api_key is required")
	}
	if cmd.Weight <= 0 {
		return nil, fmt.Errorf("weight must be greater than 0")
	}

	// TODO: Encrypt API key before storing
	encryptedKey := cmd.APIKey

	// Create new API key
	newKey := &provider_api_keys.ProviderAPIKey{
		ID:               uuid.New().String(),
		ProviderConfigID: cmd.ProviderConfigID,
		KeyName:          cmd.KeyName,
		KeyEncrypted:     encryptedKey,
		Weight:           cmd.Weight,
		IsActive:         true,
		RateLimitData:    make(map[string]interface{}),
		CreatedAt:        time.Now(),
		UpdatedAt:        time.Now(),
	}

	if err := h.apiKeyRepo.Create(ctx, newKey); err != nil {
		if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "unique constraint") {
			return nil, fmt.Errorf("API key with name '%s' already exists for this provider", cmd.KeyName)
		}
		return nil, fmt.Errorf("failed to create API key: %w", err)
	}

	// Emit event
	event := providerEvents.ProviderAPIKeyAddedEvent{
		KeyID:            newKey.ID,
		ProviderConfigID: newKey.ProviderConfigID,
		KeyName:          newKey.KeyName,
		Weight:           newKey.Weight,
		IsActive:         newKey.IsActive,
		UserID:           cmd.UserID,
		TraceID:          cmd.TraceID,
		Timestamp:        time.Now(),
	}

	if h.eventBus != nil {
		if err := h.eventBus.Publish(ctx, event); err != nil {
			fmt.Printf("failed to publish ProviderAPIKeyAddedEvent: %v\n", err)
		}
	}

	return newKey, nil
}

// HandleUpdateAPIKeyWeight handles the update API key weight command
func (h *Handler) HandleUpdateAPIKeyWeight(ctx context.Context, cmd provider.UpdateAPIKeyWeightCommand) (*provider_api_keys.ProviderAPIKey, error) {
	// Validate command
	if cmd.KeyID == "" {
		return nil, fmt.Errorf("key_id is required")
	}
	if cmd.Weight <= 0 {
		return nil, fmt.Errorf("weight must be greater than 0")
	}

	// Get existing key
	existingKey, err := h.apiKeyRepo.GetByID(ctx, cmd.KeyID)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, fmt.Errorf("API key not found")
		}
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}

	// Prevent modification of config-sourced keys
	if existingKey.Source == "config" {
		return nil, fmt.Errorf("cannot modify config-sourced API key - update YAML config instead")
	}

	oldWeight := existingKey.Weight

	// Update weight
	existingKey.Weight = cmd.Weight
	existingKey.UpdatedAt = time.Now()

	if err := h.apiKeyRepo.Update(ctx, existingKey); err != nil {
		return nil, fmt.Errorf("failed to update API key weight: %w", err)
	}

	// Emit event
	event := providerEvents.ProviderAPIKeyWeightUpdatedEvent{
		KeyID:     existingKey.ID,
		OldWeight: oldWeight,
		NewWeight: cmd.Weight,
		UserID:    cmd.UserID,
		TraceID:   cmd.TraceID,
		Timestamp: time.Now(),
	}

	if h.eventBus != nil {
		if err := h.eventBus.Publish(ctx, event); err != nil {
			fmt.Printf("failed to publish ProviderAPIKeyWeightUpdatedEvent: %v\n", err)
		}
	}

	return existingKey, nil
}

// HandleToggleAPIKey handles the toggle API key command
func (h *Handler) HandleToggleAPIKey(ctx context.Context, cmd provider.ToggleAPIKeyCommand) (*provider_api_keys.ProviderAPIKey, error) {
	// Validate command
	if cmd.KeyID == "" {
		return nil, fmt.Errorf("key_id is required")
	}

	// Get existing key
	existingKey, err := h.apiKeyRepo.GetByID(ctx, cmd.KeyID)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, fmt.Errorf("API key not found")
		}
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}

	// Prevent modification of config-sourced keys
	if existingKey.Source == "config" {
		return nil, fmt.Errorf("cannot toggle config-sourced API key - update YAML config instead")
	}

	// Toggle active status
	existingKey.IsActive = cmd.IsActive
	existingKey.UpdatedAt = time.Now()

	if err := h.apiKeyRepo.Update(ctx, existingKey); err != nil {
		return nil, fmt.Errorf("failed to toggle API key: %w", err)
	}

	// Emit event
	event := providerEvents.ProviderAPIKeyToggledEvent{
		KeyID:     existingKey.ID,
		IsActive:  cmd.IsActive,
		UserID:    cmd.UserID,
		TraceID:   cmd.TraceID,
		Timestamp: time.Now(),
	}

	if h.eventBus != nil {
		if err := h.eventBus.Publish(ctx, event); err != nil {
			fmt.Printf("failed to publish ProviderAPIKeyToggledEvent: %v\n", err)
		}
	}

	return existingKey, nil
}

// HandleDeleteProviderAPIKey handles the delete provider API key command
func (h *Handler) HandleDeleteProviderAPIKey(ctx context.Context, cmd provider.DeleteProviderAPIKeyCommand) error {
	// Validate command
	if cmd.KeyID == "" {
		return fmt.Errorf("key_id is required")
	}

	// Get existing key for event data
	existingKey, err := h.apiKeyRepo.GetByID(ctx, cmd.KeyID)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return fmt.Errorf("API key not found")
		}
		return fmt.Errorf("failed to get API key: %w", err)
	}

	// Prevent deletion of config-sourced keys
	if existingKey.Source == "config" {
		return fmt.Errorf("cannot delete config-sourced API key - update YAML config instead")
	}

	// Delete the key
	if err := h.apiKeyRepo.Delete(ctx, cmd.KeyID); err != nil {
		return fmt.Errorf("failed to delete API key: %w", err)
	}

	// Emit event
	event := providerEvents.ProviderAPIKeyDeletedEvent{
		KeyID:            existingKey.ID,
		ProviderConfigID: existingKey.ProviderConfigID,
		KeyName:          existingKey.KeyName,
		UserID:           cmd.UserID,
		TraceID:          cmd.TraceID,
		Timestamp:        time.Now(),
	}

	if h.eventBus != nil {
		if err := h.eventBus.Publish(ctx, event); err != nil {
			fmt.Printf("failed to publish ProviderAPIKeyDeletedEvent: %v\n", err)
		}
	}

	return nil
}

// HandleDeleteProvider handles the delete provider command
func (h *Handler) HandleDeleteProvider(ctx context.Context, cmd provider.DeleteProviderCommand) error {
	// Validate command
	if cmd.ProviderName == "" {
		return fmt.Errorf("provider_name is required")
	}

	// Get existing config for event data
	existingConfig, err := h.repo.Get(ctx, cmd.ProviderName)
	if err != nil {
		if isNotFoundError(err) {
			return fmt.Errorf("provider configuration not found")
		}
		return fmt.Errorf("failed to get provider configuration: %w", err)
	}

	// Delete configuration
	if err := h.repo.Delete(ctx, cmd.ProviderName); err != nil {
		return fmt.Errorf("failed to delete provider configuration: %w", err)
	}

	// Emit event
	event := providerEvents.ProviderDeletedEvent{
		ProviderName: cmd.ProviderName,
		ConfigID:     existingConfig.ID,
		UserID:       cmd.UserID,
		TraceID:      cmd.TraceID,
		Timestamp:    time.Now(),
	}

	if h.eventBus != nil {
		if err := h.eventBus.Publish(ctx, event); err != nil {
			fmt.Printf("failed to publish ProviderDeletedEvent: %v\n", err)
		}
	}

	return nil
}

// Helper function to check for not found errors
func isNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	errStr := strings.ToLower(err.Error())
	return strings.Contains(errStr, "not found") ||
		strings.Contains(errStr, "no rows") ||
		strings.Contains(errStr, "does not exist")
}

// unsetAllDefaultProviders removes the default flag from all providers
func (h *Handler) unsetAllDefaultProviders(ctx context.Context) error {
	// Get all configurations
	configs, err := h.repo.List(ctx)
	if err != nil {
		return fmt.Errorf("failed to list configurations: %w", err)
	}

	// Unset default flag for each provider
	for _, config := range configs {
		if config.CustomSettings != nil && config.CustomSettings["default"] == "true" {
			// Remove the default flag
			delete(config.CustomSettings, "default")

			// Update the configuration
			if err := h.repo.Upsert(ctx, config); err != nil {
				return fmt.Errorf("failed to update provider %s: %w", config.ProviderName, err)
			}
		}
	}

	return nil
}
