package catalog_sync

import (
	"context"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/commands"
	catalogCommands "github.com/everstacklabs/everstack/internal/commands/handlers/catalog"
)

// CatalogDBReconciler defines the interface for syncing catalog to database
type CatalogDBReconciler interface {
	ReconcileFromCatalog(ctx context.Context, mergeResult *MergeResult) error
}

// DBReconciler handles reconciliation between catalog and database using CQRS
type DBReconciler struct {
	commandBus commands.CommandBus
}

// NewDBReconciler creates a new database reconciler
func NewDBReconciler(commandBus commands.CommandBus) *DBReconciler {
	return &DBReconciler{
		commandBus: commandBus,
	}
}

// ReconcileFromCatalog syncs catalog data to database
func (r *DBReconciler) ReconcileFromCatalog(ctx context.Context, result *MergeResult) error {
	// Step 1: Sync providers to database
	if err := r.syncProviders(ctx, result); err != nil {
		return fmt.Errorf("failed to sync providers: %w", err)
	}

	// Step 2: Sync models to database
	if err := r.syncModels(ctx, result); err != nil {
		return fmt.Errorf("failed to sync models: %w", err)
	}

	return nil
}

// syncProviders syncs providers from catalog to database using CQRS commands
func (r *DBReconciler) syncProviders(ctx context.Context, result *MergeResult) error {
	// Extract provider names from merged providers
	providerNames := r.extractProviderNames(result.Providers)
	// Determine which providers are new
	newProviderSet := make(map[string]bool)
	for _, name := range result.NewProviders {
		newProviderSet[strings.ToLower(name)] = true
	}

	// Create and dispatch commands for each provider
	for _, providerName := range providerNames {
		status := "available"
		isNew := newProviderSet[strings.ToLower(providerName)]
		// Get provider data from result.Providers
		providerData := r.getProviderData(result.Providers, providerName)

		// Create and dispatch command
		cmd := catalogCommands.NewUpsertProviderFromCatalogCommand(
			providerName,
			status,
			providerData,
			isNew,
			"system",          // userID
			r.getTraceID(ctx), // traceID from context
		)

		if err := r.commandBus.Dispatch(ctx, cmd); err != nil {
			continue
		}
	}

	return nil
}

// syncModels syncs models from catalog to database using CQRS commands
func (r *DBReconciler) syncModels(ctx context.Context, result *MergeResult) error {
	if result.Models == nil || len(result.Models.Providers) == 0 {
		return nil
	}

	totalModels := 0
	newModelsCount := 0

	// Determine which models are new based on NewModels list
	newModelSet := make(map[string]bool)
	for _, modelName := range result.NewModels {
		newModelSet[strings.ToLower(modelName)] = true
	}

	// Iterate through each provider's models
	for providerName, providerConfig := range result.Models.Providers {
		// providerConfig is a ProviderConfig struct with Models field
		for _, model := range providerConfig.Models {
			qualifiedName := providerName + "/" + model.Name
			isNew := newModelSet[strings.ToLower(qualifiedName)]
			freshness := catalogModelFreshness(model.AddedInVersion, isNew)
			if freshness == "new" {
				newModelsCount++
			}

			// Create model data map
			modelData := map[string]interface{}{
				"name":               model.Name,
				"display_name":       model.DisplayName,
				"max_tokens":         model.MaxTokens,
				"capabilities":       model.Capabilities,
				"input_cost_per_1k":  model.InputCost,
				"output_cost_per_1k": model.OutputCost,
				"status":             model.Status,
				"release_date":       model.ReleaseDate,
			}

			// Create and dispatch command
			cmd := catalogCommands.NewUpsertModelFromCatalogCommand(
				providerName,
				model.Name,
				freshness,
				"available", // status
				modelData,
				isNew,
				"system",          // userID
				r.getTraceID(ctx), // traceID from context
			)

			if err := r.commandBus.Dispatch(ctx, cmd); err != nil {
				continue
			}
			totalModels++
		}
	}

	return nil
}

func catalogModelFreshness(addedInVersion string, detectedNew bool) string {
	if addedInVersion != "" || detectedNew {
		return "new"
	}
	return "stable"
}

// extractProviderNames extracts provider names from the merged providers map
func (r *DBReconciler) extractProviderNames(providers map[string]interface{}) []string {
	var names []string

	// Check if providers has the 'providers' key (raw YAML structure)
	if providersMap, ok := providers["providers"].(map[string]interface{}); ok {
		for name := range providersMap {
			names = append(names, name)
		}
	} else {
		// Direct provider map
		for name := range providers {
			names = append(names, name)
		}
	}

	return names
}

// getProviderData extracts provider data for a specific provider
func (r *DBReconciler) getProviderData(providers map[string]interface{}, providerName string) map[string]interface{} {
	if providersMap, ok := providers["providers"].(map[string]interface{}); ok {
		if data, ok := providersMap[providerName].(map[string]interface{}); ok {
			return data
		}
	} else if data, ok := providers[providerName].(map[string]interface{}); ok {
		return data
	}
	return make(map[string]interface{})
}

// getTraceID safely extracts trace ID from context
func (r *DBReconciler) getTraceID(ctx context.Context) string {
	if traceID, ok := ctx.Value("trace_id").(string); ok {
		return traceID
	}
	return "catalog-sync"
}
