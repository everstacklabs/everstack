package config_sync

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/everstacklabs/everstack/internal/domain/provider_config"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Reconciler handles synchronization between YAML and database on startup
type Reconciler struct {
	repo       *provider_config.Repository
	configPath string
}

// NewReconciler creates a new reconciler
func NewReconciler(repo *provider_config.Repository, configPath string) *Reconciler {
	return &Reconciler{
		repo:       repo,
		configPath: configPath,
	}
}

// ReconcileOnStartup compares YAML vs DB timestamps and syncs accordingly
func (r *Reconciler) ReconcileOnStartup(ctx context.Context) error {

	// Check if YAML file exists
	yamlStat, err := os.Stat(r.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("failed to stat YAML file: %w", err)
	}

	yamlModTime := yamlStat.ModTime()

	// Get all configurations from database
	dbConfigs, err := r.repo.List(ctx)
	if err != nil {
		return fmt.Errorf("failed to list database configurations: %w", err)
	}

	// Determine the newest sync time from database
	var newestDBSync time.Time
	for _, config := range dbConfigs {
		if config.SyncedToYAMLAt != nil && config.SyncedToYAMLAt.After(newestDBSync) {
			newestDBSync = *config.SyncedToYAMLAt
		}
	}

	// Decision logic:
	// - If YAML is newer than newest DB sync → load YAML into DB
	// - Otherwise → use DB as source of truth (already in DB)

	if newestDBSync.IsZero() || yamlModTime.After(newestDBSync) {
		return r.loadYAMLToDatabase(ctx)
	}

	return nil
}

// loadYAMLToDatabase loads configurations from YAML and updates database
func (r *Reconciler) loadYAMLToDatabase(ctx context.Context) error {
	// Load configurations from YAML
	yamlConfigs, err := LoadFromYAML(r.configPath)
	if err != nil {
		return fmt.Errorf("failed to load from YAML: %w", err)
	}

	// Upsert each configuration into database
	for _, config := range yamlConfigs {

		if err := r.repo.Upsert(ctx, config); err != nil {
			return fmt.Errorf("failed to upsert provider %s: %w", config.ProviderName, err)
		}

		// Mark as synced
		if err := r.repo.UpdateSyncTime(ctx, config.ProviderName); err != nil {
			logger.Warnf("config_sync: failed to update sync time for %s: %v", config.ProviderName, err)
		}
	}

	return nil
}

// ForceSyncFromYAML forces a sync from YAML to database (for manual operations)
func (r *Reconciler) ForceSyncFromYAML(ctx context.Context) error {
	return r.loadYAMLToDatabase(ctx)
}

// ForceSyncToYAML forces a sync from database to YAML (for manual operations)
func (r *Reconciler) ForceSyncToYAML(ctx context.Context) error {

	// Get all configurations from database
	configs, err := r.repo.List(ctx)
	if err != nil {
		return fmt.Errorf("failed to list configurations: %w", err)
	}

	// Write to YAML
	if err := SyncToYAML(r.configPath, configs); err != nil {
		return fmt.Errorf("failed to sync to YAML: %w", err)
	}

	// Update sync times
	for _, config := range configs {
		if err := r.repo.UpdateSyncTime(ctx, config.ProviderName); err != nil {
			logger.Warnf("config_sync: failed to update sync time for %s: %v", config.ProviderName, err)
		}
	}

	return nil
}
