package catalog_sync

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Service manages catalog synchronization
type Service struct {
	config  *Config
	fetcher *Fetcher
	cache   *Cache
	merger  *Merger

	// State
	mu                sync.RWMutex
	isRunning         bool
	lastSync          time.Time
	currentVersion    string
	remoteVersion     string
	hasUpdates        bool
	newModelsCount    int
	newProvidersCount int
	newModelsList     []string // Actual list of new model names
	newProvidersList  []string // Actual list of new provider names
	updatedModelsList []string // List of updated models
	deprecatedList    []string // List of deprecated items

	// Embedded catalogs for fallback
	embeddedModels    *validator.ModelsConfig
	embeddedProviders map[string]interface{}

	// Merged catalogs (embedded + remote/local)
	mergedProviders map[string]interface{}

	// Database reconciler for syncing to DB
	dbReconciler CatalogDBReconciler

	// Catalog refresher for notifying provider catalog to reload
	catalogRefresher CatalogRefresher
}

// CatalogRefresher interface for notifying catalog updates
type CatalogRefresher interface {
	Refresh() error
}

// NewService creates a new catalog sync service
func NewService(config *Config, embeddedModels *validator.ModelsConfig, embeddedProviders map[string]interface{}) *Service {
	// Create fetcher based on source type
	var fetcher *Fetcher
	if config.Source == "local" {
		fetcher = NewLocalFetcher(config.LocalPath)
	} else {
		fetcher = NewFetcher(config.RemoteURL, config.Timeout, config.MaxRetries, config.RetryDelay)
	}

	cache := NewCache(config.CacheDir)
	merger := NewMerger(embeddedModels, embeddedProviders)

	return &Service{
		config:            config,
		fetcher:           fetcher,
		cache:             cache,
		merger:            merger,
		embeddedModels:    embeddedModels,
		embeddedProviders: embeddedProviders,
		mergedProviders:   embeddedProviders, // Initialize with embedded
	}
}

// Start starts the catalog sync service
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.isRunning {
		return fmt.Errorf("service is already running")
	}

	s.isRunning = true

	// Start background sync goroutine
	go s.backgroundSync(ctx)

	// Initial sync - immediate for all sources
	go func() {
		if err := s.syncCatalog(ctx, false); err != nil {
			logger.Warnf("catalog_sync: initial catalog sync failed: %v", err)
		}
	}()

	return nil
}

// Stop stops the catalog sync service
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.isRunning = false
}

// GetStatus returns current catalog status
func (s *Service) GetStatus() (string, string, bool, int, int, time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.currentVersion, s.remoteVersion, s.hasUpdates, s.newModelsCount, s.newProvidersCount, s.lastSync
}

// GetSyncSource returns the sync source (URL for remote, path for local)
func (s *Service) GetSyncSource() string {
	if s.config.Source == "local" {
		return s.config.LocalPath
	}
	return s.config.RemoteURL
}

// IsAutoSyncEnabled returns whether auto-sync is enabled
func (s *Service) IsAutoSyncEnabled() bool {
	return s.config.EnableAutoSync
}

// TriggerSync triggers a manual catalog sync
func (s *Service) TriggerSync(ctx context.Context) error {
	logger.Debug("catalog_sync: manual sync triggered")
	err := s.syncCatalog(ctx, true)
	if err != nil {
		logger.Errorf("catalog_sync: manual sync failed: %v", err)
		return err
	}
	logger.Debug("catalog_sync: manual sync completed successfully")
	return nil
}

// GetCachedCatalog returns the cached catalog
func (s *Service) GetCachedCatalog() (*validator.ModelsConfig, error) {
	if !s.cache.HasCache() {
		return s.embeddedModels, nil
	}

	files, err := s.cache.LoadCatalog()
	if err != nil {
		return s.embeddedModels, err
	}

	// Parse cached models
	models, err := validator.ParseModelsDefaults(files.Models)
	if err != nil {
		return s.embeddedModels, err
	}

	return models, nil
}

// GetCachedProviders returns the merged providers (embedded + remote/local)
func (s *Service) GetCachedProviders() map[string]interface{} {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Return merged providers (will be embedded on first load, then merged after sync)
	return s.mergedProviders
}

// GetNewModels returns the list of new models from last sync
func (s *Service) GetNewModels() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.newModelsList
}

// GetNewProviders returns the list of new providers from last sync
func (s *Service) GetNewProviders() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.newProvidersList
}

// GetUpdatedModels returns the list of updated models from last sync
func (s *Service) GetUpdatedModels() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.updatedModelsList
}

// GetDeprecatedItems returns the list of deprecated items from last sync
func (s *Service) GetDeprecatedItems() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.deprecatedList
}

// backgroundSync runs the background sync loop
func (s *Service) backgroundSync(ctx context.Context) {
	ticker := time.NewTicker(s.config.SyncInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.config.EnableAutoSync {
				if err := s.syncCatalog(ctx, false); err != nil {
					logger.Warnf("catalog_sync: background catalog sync failed: %v", err)
				}
			}
		}
	}
}

// syncCatalog performs a catalog sync
func (s *Service) syncCatalog(ctx context.Context, force bool) error {
	// Check if we have updates available
	remoteVersion, err := s.fetcher.FetchVersion(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch remote version: %w", err)
	}

	// Get current cached version
	cachedVersion, _ := s.cache.GetCachedVersion()

	// Check if we need to sync
	if !force && cachedVersion == remoteVersion {
		s.mu.Lock()
		s.remoteVersion = remoteVersion
		s.hasUpdates = false
		s.mu.Unlock()
		return nil
	}

	// Fetch full catalog
	files, err := s.fetcher.FetchCatalog(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch catalog: %w", err)
	}

	// Merge with embedded catalog
	mergeResult, err := s.merger.MergeCatalogs(files)
	if err != nil {
		return fmt.Errorf("failed to merge catalogs: %w", err)
	}

	// Save to cache
	if err := s.cache.SaveCatalog(files); err != nil {
		return fmt.Errorf("failed to save catalog: %w", err)
	}

	// Update metadata
	metadata, err := s.cache.GetMetadata()
	if err != nil {
		metadata = &CacheMetadata{}
	}
	metadata.Version = files.Version
	metadata.LastCheck = time.Now()
	metadata.LastSync = time.Now()
	metadata.NewModels = len(mergeResult.NewModels)
	metadata.NewProviders = len(mergeResult.NewProviders)
	if err := s.cache.UpdateMetadata(metadata); err != nil {
		logger.Warnf("catalog_sync: failed to update metadata: %v", err)
	}

	// Update service state
	s.mu.Lock()
	s.currentVersion = files.Version // Update to the NEW version after sync
	s.remoteVersion = remoteVersion
	s.hasUpdates = len(mergeResult.NewModels) > 0 || len(mergeResult.NewProviders) > 0
	s.newModelsCount = len(mergeResult.NewModels)
	s.newProvidersCount = len(mergeResult.NewProviders)
	s.newModelsList = mergeResult.NewModels         // Store list of new models
	s.newProvidersList = mergeResult.NewProviders   // Store list of new providers
	s.updatedModelsList = mergeResult.UpdatedModels // Store list of updated models
	s.deprecatedList = mergeResult.DeprecatedModels // Store list of deprecated items
	s.mergedProviders = mergeResult.Providers       // Store merged providers
	s.lastSync = time.Now()
	s.mu.Unlock()

	// Trigger database reconciliation if reconciler is set
	if s.dbReconciler != nil {
		if err := s.dbReconciler.ReconcileFromCatalog(ctx, mergeResult); err != nil {
			logger.Warnf("catalog_sync: failed to reconcile catalog to DB: %v", err)
			// Don't fail the sync if DB reconciliation fails
		}
	}

	// Trigger catalog refresh to reload the in-memory provider catalog
	if s.catalogRefresher != nil {
		if err := s.catalogRefresher.Refresh(); err != nil {
			logger.Warnf("catalog_sync: failed to refresh provider catalog: %v", err)
			// Don't fail the sync if refresh fails
		} else {
			logger.Infof("catalog_sync: provider catalog refreshed successfully")
		}
	}

	return nil
}

// SetDBReconciler sets the database reconciler for this service
func (s *Service) SetDBReconciler(reconciler CatalogDBReconciler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dbReconciler = reconciler
}

// SetCatalogRefresher sets the catalog refresher to notify on updates
func (s *Service) SetCatalogRefresher(refresher CatalogRefresher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.catalogRefresher = refresher
}
