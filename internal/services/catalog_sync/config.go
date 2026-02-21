package catalog_sync

import (
	"os"
	"time"
)

// Config holds configuration for catalog sync service
type Config struct {
	// Source type: "remote" or "local"
	Source string

	// Remote catalog URL (used when Source is "remote")
	RemoteURL string

	// Local catalog path (used when Source is "local")
	LocalPath string

	// Enable automatic syncing (default: true, can be disabled via settings)
	EnableAutoSync bool

	// Sync interval (default: 24h)
	SyncInterval time.Duration

	// Local cache directory
	CacheDir string

	// HTTP client timeout
	Timeout time.Duration

	// Retry configuration
	MaxRetries int
	RetryDelay time.Duration
}

// DefaultConfig returns default configuration
func DefaultConfig() *Config {
	// Determine source type from environment
	source := "remote"
	if envSource := os.Getenv("EVS_CATALOG_SOURCE"); envSource != "" {
		source = envSource
	}

	// Allow override of remote URL via environment variable
	// Points to the public model-catalog repository
	remoteURL := "https://raw.githubusercontent.com/everstacklabs/model-catalog/main"
	if envURL := os.Getenv("EVS_CATALOG_URL"); envURL != "" {
		remoteURL = envURL
	}

	// Allow override of local path via environment variable
	localPath := "model-catalog"
	if envPath := os.Getenv("EVS_CATALOG_LOCAL_PATH"); envPath != "" {
		localPath = envPath
	}

	// Check if catalog sync is enabled via environment variable
	// Default to enabled since remote catalog is publicly available at:
	// https://github.com/everstacklabs/model-catalog
	enableAutoSync := true
	if os.Getenv("EVS_CATALOG_SYNC_ENABLED") == "false" {
		enableAutoSync = false
	}

	return &Config{
		Source:         source,
		RemoteURL:      remoteURL,
		LocalPath:      localPath,
		EnableAutoSync: enableAutoSync,
		SyncInterval:   24 * time.Hour,
		CacheDir:       "data/catalog",
		Timeout:        30 * time.Second,
		MaxRetries:     3,
		RetryDelay:     5 * time.Second,
	}
}
