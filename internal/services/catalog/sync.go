package catalog

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/modelidentity"
	"gopkg.in/yaml.v3"
)

const (
	// DefaultRepoURL is the default GitHub raw URL for the model catalog.
	// Points to the public llm-catalog repository, carried over from the
	// pre-rename model-catalog repository under the old organization.
	DefaultRepoURL = "https://raw.githubusercontent.com/everstacklabs/llm-catalog/main"
)

// CatalogManifest represents the manifest.yaml structure for remote sync
type CatalogManifest struct {
	Version       string             `yaml:"version"`
	GeneratedAt   string             `yaml:"generated_at"`
	SchemaVersion string             `yaml:"schema_version"`
	Providers     []ManifestProvider `yaml:"providers"`
}

// ManifestProvider represents a provider entry in the manifest
type ManifestProvider struct {
	Name   string   `yaml:"name"`
	Files  []string `yaml:"files"`
	Models []string `yaml:"models"`
}

// RemoteSyncService handles syncing catalog from remote repository
type RemoteSyncService struct {
	repoURL       string
	pinnedVersion string // If set, fetches from a specific tagged version
	client        *http.Client
}

// NewRemoteSyncService creates a new remote sync service
// repoURL: custom repository URL (empty for default)
// pinnedVersion: specific version to pin to (e.g., "v2.0.1"), empty for latest
func NewRemoteSyncService(repoURL string) *RemoteSyncService {
	if repoURL == "" {
		repoURL = DefaultRepoURL
	}

	return &RemoteSyncService{
		repoURL: repoURL,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// NewRemoteSyncServiceWithVersion creates a remote sync service pinned to a specific version
// version: the version tag to pin to (e.g., "v2.0.1")
func NewRemoteSyncServiceWithVersion(version string) *RemoteSyncService {
	// Build URL with version tag instead of "main"
	repoURL := fmt.Sprintf("https://raw.githubusercontent.com/everstacklabs/llm-catalog/%s", version)

	return &RemoteSyncService{
		repoURL:       repoURL,
		pinnedVersion: version,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// GetPinnedVersion returns the pinned version, if any
func (s *RemoteSyncService) GetPinnedVersion() string {
	return s.pinnedVersion
}

// IsPinned returns true if the service is pinned to a specific version
func (s *RemoteSyncService) IsPinned() bool {
	return s.pinnedVersion != ""
}

// CheckForUpdates compares local vs remote version
// If the service is pinned to a specific version, it only reports an update
// if the current version doesn't match the pinned version
func (s *RemoteSyncService) CheckForUpdates(currentVersion string) (bool, string, error) {
	// If pinned to a specific version, check against that
	if s.pinnedVersion != "" {
		pinnedVersionClean := strings.TrimPrefix(s.pinnedVersion, "v")
		if currentVersion == pinnedVersionClean || currentVersion == s.pinnedVersion {
			return false, s.pinnedVersion, nil
		}
		return true, s.pinnedVersion, nil
	}

	// Fetch remote version
	remoteVersion, err := s.fetchFile("version.txt")
	if err != nil {
		return false, "", fmt.Errorf("failed to fetch remote version: %w", err)
	}

	remoteVersionStr := strings.TrimSpace(string(remoteVersion))

	// Simple version comparison (can be enhanced with semver)
	if remoteVersionStr != currentVersion && remoteVersionStr != "" {
		return true, remoteVersionStr, nil
	}

	return false, remoteVersionStr, nil
}

// SyncFromRemote fetches catalog from remote and returns the data
// It first tries manifest-based sync, then falls back to legacy flat files
func (s *RemoteSyncService) SyncFromRemote() (models, providers []byte, version string, err error) {
	// Try manifest-based sync first (new hierarchical structure)
	modelsData, providersData, version, err := s.syncFromManifest()
	if err == nil {
		return modelsData, providersData, version, nil
	}

	logger.Warnf("catalog_sync: manifest-based sync failed, falling back to legacy: %v", err)

	// Fallback to legacy flat file sync
	return s.syncFromLegacyFiles()
}

// syncFromManifest fetches catalog using the manifest.yaml approach
func (s *RemoteSyncService) syncFromManifest() (models, providers []byte, version string, err error) {
	// Fetch manifest.yaml
	manifestData, err := s.fetchFile("manifest.yaml")
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to fetch manifest.yaml: %w", err)
	}

	var manifest CatalogManifest
	if err := yaml.Unmarshal(manifestData, &manifest); err != nil {
		return nil, nil, "", fmt.Errorf("failed to parse manifest.yaml: %w", err)
	}

	version = manifest.Version

	// Fetch all provider and model files in parallel
	type fileResult struct {
		path string
		data []byte
		err  error
	}

	var allFiles []string
	for _, provider := range manifest.Providers {
		allFiles = append(allFiles, provider.Files...)
		allFiles = append(allFiles, provider.Models...)
	}

	results := make(chan fileResult, len(allFiles))
	var wg sync.WaitGroup

	// Limit concurrent requests
	semaphore := make(chan struct{}, 10)

	for _, filePath := range allFiles {
		wg.Add(1)
		go func(path string) {
			defer wg.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			data, fetchErr := s.fetchFile(path)
			results <- fileResult{path: path, data: data, err: fetchErr}
		}(filePath)
	}

	// Close results channel when all goroutines complete
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect results
	fileContents := make(map[string][]byte)
	for result := range results {
		if result.err != nil {
			logger.Warnf("catalog_sync: failed to fetch %s: %v", result.path, result.err)
			continue
		}
		fileContents[result.path] = result.data
	}

	// Aggregate into legacy format for backward compatibility
	modelsData, providersData, err := s.aggregateCatalogFiles(manifest.Providers, fileContents)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to aggregate catalog files: %w", err)
	}

	return modelsData, providersData, version, nil
}

// syncFromLegacyFiles fetches catalog using legacy flat files
func (s *RemoteSyncService) syncFromLegacyFiles() (models, providers []byte, version string, err error) {
	// Fetch models.yaml
	modelsData, err := s.fetchFile("models.yaml")
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to fetch models.yaml: %w", err)
	}

	// Fetch providers.yaml
	providersData, err := s.fetchFile("providers.yaml")
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to fetch providers.yaml: %w", err)
	}

	// Fetch version.txt
	versionData, err := s.fetchFile("version.txt")
	if err != nil {
		logger.Warnf("catalog_sync: failed to fetch version.txt: %v", err)
		version = "unknown"
	} else {
		version = strings.TrimSpace(string(versionData))
	}

	return modelsData, providersData, version, nil
}

// aggregateCatalogFiles combines fetched files into legacy models/providers format
func (s *RemoteSyncService) aggregateCatalogFiles(providers []ManifestProvider, files map[string][]byte) (models, providersYAML []byte, err error) {
	modelsConfig := map[string]interface{}{
		"providers": make(map[string]interface{}),
	}
	providersConfig := map[string]interface{}{
		"providers": make(map[string]interface{}),
	}

	for _, provider := range providers {
		// Find provider.yaml file
		var providerData map[string]interface{}
		for _, filePath := range provider.Files {
			if strings.HasSuffix(filePath, "provider.yaml") {
				if data, ok := files[filePath]; ok {
					if err := yaml.Unmarshal(data, &providerData); err != nil {
						logger.Warnf("catalog_sync: failed to parse %s: %v", filePath, err)
						continue
					}
					break
				}
			}
		}

		if providerData == nil {
			logger.Warnf("catalog_sync: no provider.yaml found for %s", provider.Name)
			continue
		}

		// Load all models for this provider
		var modelsList []map[string]interface{}
		for _, modelPath := range provider.Models {
			if data, ok := files[modelPath]; ok {
				var modelData map[string]interface{}
				if err := yaml.Unmarshal(data, &modelData); err != nil {
					logger.Warnf("catalog_sync: failed to parse %s: %v", modelPath, err)
					continue
				}
				// Convert to legacy format
				legacyModel := convertModelToLegacy(provider.Name, modelData)
				modelsList = append(modelsList, legacyModel)
			}
		}

		// Build legacy models provider entry
		modelsConfig["providers"].(map[string]interface{})[provider.Name] = map[string]interface{}{
			"name":     providerData["display_name"],
			"base_url": providerData["base_url"],
			"models":   modelsList,
		}

		// Build legacy providers entry
		providersConfig["providers"].(map[string]interface{})[provider.Name] = providerData
	}

	models, err = yaml.Marshal(modelsConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal models: %w", err)
	}

	providersYAML, err = yaml.Marshal(providersConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal providers: %w", err)
	}

	return models, providersYAML, nil
}

// convertModelToLegacy converts new model format to legacy format
func convertModelToLegacy(provider string, model map[string]interface{}) map[string]interface{} {
	modelName, _ := model["name"].(string)
	publisher, _ := model["publisher"].(string)
	canonicalModelID, _ := model["canonical_model_id"].(string)
	identity := modelidentity.ResolveWithOverrides(
		provider,
		modelName,
		publisher,
		canonicalModelID,
	)
	legacy := map[string]interface{}{
		"name":               model["name"],
		"display_name":       model["display_name"],
		"status":             model["status"],
		"publisher":          identity.Publisher,
		"canonical_model_id": identity.CanonicalModelID,
	}
	if releaseDate, ok := model["release_date"]; ok {
		legacy["release_date"] = releaseDate
	}

	// Handle cost
	if cost, ok := model["cost"].(map[string]interface{}); ok {
		if v, ok := cost["input_per_1k"]; ok {
			legacy["input_cost_per_1k"] = v
		}
		if v, ok := cost["output_per_1k"]; ok {
			legacy["output_cost_per_1k"] = v
		}
	}

	// Handle limits
	if limits, ok := model["limits"].(map[string]interface{}); ok {
		if v, ok := limits["max_tokens"]; ok {
			legacy["max_tokens"] = v
		}
	}

	// Handle capabilities
	if caps, ok := model["capabilities"]; ok {
		legacy["capabilities"] = caps
	}

	return legacy
}

// DownloadAndCache fetches from remote and updates the cache
func (s *RemoteSyncService) DownloadAndCache(cache *Cache) error {
	logger.Info("catalog_sync: downloading catalog from remote repository")

	models, providers, version, err := s.SyncFromRemote()
	if err != nil {
		return fmt.Errorf("failed to sync from remote: %w", err)
	}

	// Update cache
	if err := cache.Refresh(models, providers); err != nil {
		return fmt.Errorf("failed to refresh cache: %w", err)
	}

	// Update version
	if version != "" {
		cache.SetVersion(version)
	}

	logger.Infof("catalog_sync: successfully synced catalog version %s", version)
	return nil
}

// fetchFile fetches a single file from the remote repository
func (s *RemoteSyncService) fetchFile(filename string) ([]byte, error) {
	url := fmt.Sprintf("%s/%s", s.repoURL, filename)

	resp, err := s.client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, resp.Status)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	return data, nil
}

// StartPeriodicSync runs a background sync job at the specified interval
func (s *RemoteSyncService) StartPeriodicSync(ctx context.Context, cache *Cache, intervalStr string) {
	interval, err := time.ParseDuration(intervalStr)
	if err != nil {
		logger.Errorf("catalog_sync: invalid interval %s, defaulting to 24h: %v", intervalStr, err)
		interval = 24 * time.Hour
	}

	logger.Infof("catalog_sync: starting periodic sync job (interval: %s)", interval)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Initial sync after a short delay
	time.Sleep(5 * time.Minute)
	s.syncOnce(ctx, cache)

	for {
		select {
		case <-ctx.Done():
			logger.Info("catalog_sync: stopping periodic sync job")
			return
		case <-ticker.C:
			s.syncOnce(ctx, cache)
		}
	}
}

// syncOnce performs a single sync operation
func (s *RemoteSyncService) syncOnce(ctx context.Context, cache *Cache) {
	logger.Info("catalog_sync: starting scheduled sync")

	currentVersion := cache.GetVersion()

	// Check for updates
	hasUpdate, remoteVersion, err := s.CheckForUpdates(currentVersion)
	if err != nil {
		logger.Errorf("catalog_sync: failed to check for updates: %v", err)
		return
	}

	if !hasUpdate {
		logger.Infof("catalog_sync: catalog is up-to-date (version: %s)", currentVersion)
		return
	}

	logger.Infof("catalog_sync: new version available: %s (current: %s)", remoteVersion, currentVersion)

	// Download and cache
	if err := s.DownloadAndCache(cache); err != nil {
		logger.Errorf("catalog_sync: failed to download and cache: %v", err)
		return
	}

	logger.Infof("catalog_sync: successfully updated catalog to version %s", remoteVersion)
}

// TriggerManualSync triggers an immediate sync (for UI "Sync Now" button)
func (s *RemoteSyncService) TriggerManualSync(cache *Cache) error {
	logger.Info("catalog_sync: manual sync triggered")

	currentVersion := cache.GetVersion()

	// Check for updates
	hasUpdate, remoteVersion, err := s.CheckForUpdates(currentVersion)
	if err != nil {
		return fmt.Errorf("failed to check for updates: %w", err)
	}

	if !hasUpdate {
		logger.Infof("catalog_sync: catalog is already up-to-date (version: %s)", currentVersion)
		return nil
	}

	logger.Infof("catalog_sync: new version available: %s (current: %s)", remoteVersion, currentVersion)

	// Download and cache
	if err := s.DownloadAndCache(cache); err != nil {
		return fmt.Errorf("failed to download and cache: %w", err)
	}

	logger.Infof("catalog_sync: successfully updated catalog to version %s", remoteVersion)
	return nil
}
