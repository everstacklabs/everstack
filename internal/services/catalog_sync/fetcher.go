package catalog_sync

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Fetcher handles fetching catalog files from remote URL or local filesystem
type Fetcher struct {
	client     *http.Client
	baseURL    string
	basePath   string
	isLocal    bool
	maxRetries int
	retryDelay time.Duration
}

// NewFetcher creates a new remote catalog fetcher
func NewFetcher(baseURL string, timeout time.Duration, maxRetries int, retryDelay time.Duration) *Fetcher {
	return &Fetcher{
		client: &http.Client{
			Timeout: timeout,
		},
		baseURL:    baseURL,
		isLocal:    false,
		maxRetries: maxRetries,
		retryDelay: retryDelay,
	}
}

// NewLocalFetcher creates a new local filesystem catalog fetcher
func NewLocalFetcher(basePath string) *Fetcher {
	return &Fetcher{
		basePath: basePath,
		isLocal:  true,
	}
}

// CatalogFiles represents the catalog files
type CatalogFiles struct {
	Models    []byte
	Providers []byte
	Version   string
	Changelog []byte
}

// FetchCatalog fetches all catalog files from remote URL
func (f *Fetcher) FetchCatalog(ctx context.Context) (*CatalogFiles, error) {
	files := &CatalogFiles{}

	// Fetch version first
	version, err := f.fetchFile(ctx, "version.txt")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch version: %w", err)
	}
	files.Version = string(version)

	// Fetch models.yaml
	models, err := f.fetchFile(ctx, "models.yaml")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch models: %w", err)
	}
	files.Models = models

	// Fetch providers.yaml
	providers, err := f.fetchFile(ctx, "providers.yaml")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch providers: %w", err)
	}
	files.Providers = providers

	// Fetch changelog.yaml
	changelog, err := f.fetchFile(ctx, "changelog.yaml")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch changelog: %w", err)
	}
	files.Changelog = changelog

	return files, nil
}

// FetchVersion fetches only the version file
func (f *Fetcher) FetchVersion(ctx context.Context) (string, error) {
	version, err := f.fetchFile(ctx, "version.txt")
	if err != nil {
		return "", fmt.Errorf("failed to fetch version: %w", err)
	}
	return string(version), nil
}

// fetchFile fetches a single file with retry logic
func (f *Fetcher) fetchFile(ctx context.Context, filename string) ([]byte, error) {
	// For local filesystem, read directly
	if f.isLocal {
		return f.fetchLocalFile(filename)
	}

	// For remote, use HTTP with retry logic
	url := fmt.Sprintf("%s/%s", f.baseURL, filename)

	var lastErr error
	for attempt := 0; attempt <= f.maxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(f.retryDelay * time.Duration(attempt)):
			}
		}

		data, err := f.doFetch(ctx, url, filename)
		if err == nil {
			return data, nil
		}
		lastErr = err
	}

	return nil, fmt.Errorf("failed after %d attempts: %w", f.maxRetries+1, lastErr)
}

// fetchLocalFile reads a file from the local filesystem
func (f *Fetcher) fetchLocalFile(filename string) ([]byte, error) {
	path := filepath.Join(f.basePath, filename)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read local file %s: %w", path, err)
	}
	// Trim trailing newlines/whitespace from version string
	if filename == "version.txt" {
		data = []byte(strings.TrimSpace(string(data)))
	}
	return data, nil
}

// doFetch performs a single fetch attempt
func (f *Fetcher) doFetch(ctx context.Context, url, filename string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Add headers to prevent caching issues
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("User-Agent", "Everstack-Gateway/1.0")

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch %s: %w", filename, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to fetch %s: status %d", filename, resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response for %s: %w", filename, err)
	}

	return data, nil
}
