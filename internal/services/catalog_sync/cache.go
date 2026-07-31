package catalog_sync

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Cache manages local filesystem cache for catalog files
type Cache struct {
	cacheDir string
}

// NewCache creates a new cache manager
func NewCache(cacheDir string) *Cache {
	return &Cache{
		cacheDir: cacheDir,
	}
}

// CacheMetadata holds metadata about cached files
type CacheMetadata struct {
	Version      string    `json:"version"`
	LastCheck    time.Time `json:"last_check"`
	LastSync     time.Time `json:"last_sync"`
	NewModels    int       `json:"new_models"`
	NewProviders int       `json:"new_providers"`
}

// EnsureCacheDir ensures the cache directory exists
func (c *Cache) EnsureCacheDir() error {
	return os.MkdirAll(c.cacheDir, 0755)
}

// SaveCatalog saves catalog files to cache
func (c *Cache) SaveCatalog(files *CatalogFiles) error {
	if err := c.EnsureCacheDir(); err != nil {
		return fmt.Errorf("failed to create cache directory: %w", err)
	}

	// Save models.yaml
	if err := c.saveFile("models.yaml", files.Models); err != nil {
		return fmt.Errorf("failed to save models: %w", err)
	}

	// Save providers.yaml
	if err := c.saveFile("providers.yaml", files.Providers); err != nil {
		return fmt.Errorf("failed to save providers: %w", err)
	}

	// Save version.txt
	if err := c.saveFile("version.txt", []byte(files.Version)); err != nil {
		return fmt.Errorf("failed to save version: %w", err)
	}

	// Save changelog.yaml
	if err := c.saveFile("changelog.yaml", files.Changelog); err != nil {
		return fmt.Errorf("failed to save changelog: %w", err)
	}

	// Save metadata
	metadata := &CacheMetadata{
		Version:   files.Version,
		LastCheck: time.Now(),
		LastSync:  time.Now(),
	}

	if err := c.saveMetadata(metadata); err != nil {
		return fmt.Errorf("failed to save metadata: %w", err)
	}

	return nil
}

// LoadCatalog loads catalog files from cache
func (c *Cache) LoadCatalog() (*CatalogFiles, error) {
	files := &CatalogFiles{}

	// Load models.yaml
	models, err := c.loadFile("models.yaml")
	if err != nil {
		return nil, fmt.Errorf("failed to load models: %w", err)
	}
	files.Models = models

	// Load providers.yaml
	providers, err := c.loadFile("providers.yaml")
	if err != nil {
		return nil, fmt.Errorf("failed to load providers: %w", err)
	}
	files.Providers = providers

	// Load version.txt
	version, err := c.loadFile("version.txt")
	if err != nil {
		return nil, fmt.Errorf("failed to load version: %w", err)
	}
	files.Version = string(version)

	// Load changelog.yaml
	changelog, err := c.loadFile("changelog.yaml")
	if err != nil {
		return nil, fmt.Errorf("failed to load changelog: %w", err)
	}
	files.Changelog = changelog

	return files, nil
}

// GetCachedVersion gets the cached version
func (c *Cache) GetCachedVersion() (string, error) {
	version, err := c.loadFile("version.txt")
	if err != nil {
		return "", err
	}
	return string(version), nil
}

// LoadChangelog loads only the durable changelog. It intentionally does not
// require the other cache files so notification reads remain independent.
func (c *Cache) LoadChangelog() ([]byte, error) {
	return c.loadFile("changelog.yaml")
}

// GetMetadata gets cache metadata
func (c *Cache) GetMetadata() (*CacheMetadata, error) {
	data, err := os.ReadFile(filepath.Join(c.cacheDir, "metadata.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return &CacheMetadata{}, nil
		}
		return nil, err
	}

	var metadata CacheMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return nil, err
	}

	return &metadata, nil
}

// UpdateMetadata updates cache metadata
func (c *Cache) UpdateMetadata(metadata *CacheMetadata) error {
	return c.saveMetadata(metadata)
}

// HasCache checks if cache exists
func (c *Cache) HasCache() bool {
	versionFile := filepath.Join(c.cacheDir, "version.txt")
	_, err := os.Stat(versionFile)
	return err == nil
}

// saveFile saves a file to cache (atomic write)
func (c *Cache) saveFile(filename string, data []byte) error {
	filePath := filepath.Join(c.cacheDir, filename)

	// Write to temporary file first, then rename for atomicity
	tempPath := filePath + ".tmp"
	if err := os.WriteFile(tempPath, data, 0644); err != nil {
		return err
	}

	return os.Rename(tempPath, filePath)
}

// loadFile loads a file from cache
func (c *Cache) loadFile(filename string) ([]byte, error) {
	filePath := filepath.Join(c.cacheDir, filename)
	return os.ReadFile(filePath)
}

// saveMetadata saves cache metadata
func (c *Cache) saveMetadata(metadata *CacheMetadata) error {
	data, err := json.Marshal(metadata)
	if err != nil {
		return err
	}

	filePath := filepath.Join(c.cacheDir, "metadata.json")
	return os.WriteFile(filePath, data, 0644)
}
