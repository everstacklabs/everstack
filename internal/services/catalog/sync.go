package catalog

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

const (
	// DefaultRepoURL is the default GitHub raw URL for the model catalog
	DefaultRepoURL = "https://raw.githubusercontent.com/everstack/model-catalog/main"
)

// RemoteSyncService handles syncing catalog from remote repository
type RemoteSyncService struct {
	repoURL string
	client  *http.Client
}

// NewRemoteSyncService creates a new remote sync service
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

// CheckForUpdates compares local vs remote version
func (s *RemoteSyncService) CheckForUpdates(currentVersion string) (bool, string, error) {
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
func (s *RemoteSyncService) SyncFromRemote() (models, providers []byte, version string, err error) {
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
