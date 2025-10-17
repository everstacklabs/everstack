package catalog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Service provides model catalog operations
type Service struct {
	cache         *Cache
	embeddedFiles map[string][]byte // embedded catalog files
	source        string            // "filesystem" or "embedded"
}

// NewService creates a new catalog service
func NewService(embeddedModels, embeddedProviders []byte) *Service {
	return &Service{
		cache: NewCache(),
		embeddedFiles: map[string][]byte{
			"models.yaml":    embeddedModels,
			"providers.yaml": embeddedProviders,
		},
	}
}

// LoadCatalog auto-detects source (filesystem if dev, embedded if production) and loads catalog
func (s *Service) LoadCatalog() error {
	// Try filesystem first (for local development)
	modelsPath := "model-catalog/models.yaml"
	providersPath := "model-catalog/providers.yaml"
	versionPath := "model-catalog/version.txt"

	modelsData, modelsErr := os.ReadFile(modelsPath)
	providersData, providersErr := os.ReadFile(providersPath)

	if modelsErr == nil && providersErr == nil {
		// Running from source - use filesystem
		s.source = "filesystem"
		logger.Debugf("catalog: loaded from filesystem (local development mode)")

		// Load version if available
		if versionData, err := os.ReadFile(versionPath); err == nil {
			s.cache.SetVersion(strings.TrimSpace(string(versionData)))
		}

		return s.cache.Load(modelsData, providersData)
	}

	// Fallback to embedded catalog (production binary)
	if s.embeddedFiles["models.yaml"] != nil && s.embeddedFiles["providers.yaml"] != nil {
		s.source = "embedded"
		logger.Debugf("catalog: loaded from embedded binary (production mode)")

		return s.cache.Load(s.embeddedFiles["models.yaml"], s.embeddedFiles["providers.yaml"])
	}

	return fmt.Errorf("catalog: failed to load from filesystem or embedded sources")
}

// GetModels returns cached model definitions
func (s *Service) GetModels() *Cache {
	return s.cache
}

// GetProviders returns cached provider definitions
func (s *Service) GetProviders() *Cache {
	return s.cache
}

// ValidateModel checks if a model exists in the catalog
func (s *Service) ValidateModel(provider, model string) error {
	if _, ok := s.cache.GetModel(provider, model); !ok {
		// Get available models for helpful error
		if models, ok := s.cache.GetAllModels(provider); ok && len(models) > 0 {
			modelNames := make([]string, 0, len(models))
			for _, m := range models {
				modelNames = append(modelNames, m.Name)
			}
			return fmt.Errorf("model '%s' not found in catalog for provider '%s'. Available models: %v",
				model, provider, modelNames)
		}
		return fmt.Errorf("model '%s' not found in catalog for provider '%s' (provider has no models)",
			model, provider)
	}
	return nil
}

// ValidateProvider checks if a provider is supported
func (s *Service) ValidateProvider(provider string) error {
	if _, ok := s.cache.GetProvider(provider); !ok {
		// Get available providers for helpful error
		allProviders := s.cache.GetAllProviders()
		providerNames := make([]string, 0, len(allProviders))
		for _, p := range allProviders {
			providerNames = append(providerNames, p.Name)
		}
		return fmt.Errorf("provider '%s' not supported. Available providers: %v",
			provider, providerNames)
	}
	return nil
}

// GetSource returns the catalog source ("filesystem" or "embedded")
func (s *Service) GetSource() string {
	return s.source
}

// GetVersion returns the catalog version
func (s *Service) GetVersion() string {
	return s.cache.GetVersion()
}

// GetCache returns the underlying cache (for direct access)
func (s *Service) GetCache() *Cache {
	return s.cache
}

// StartBackgroundSync starts a background job to sync catalog from remote
// This will be implemented in sync.go
func (s *Service) StartBackgroundSync(ctx context.Context, interval string, syncService *RemoteSyncService) {
	if syncService == nil {
		logger.Warn("catalog: background sync disabled (sync service not initialized)")
		return
	}

	go syncService.StartPeriodicSync(ctx, s.cache, interval)
}

// ReloadFromFilesystem forces a reload from filesystem (for testing/dev)
func (s *Service) ReloadFromFilesystem() error {
	modelsPath := "model-catalog/models.yaml"
	providersPath := "model-catalog/providers.yaml"
	versionPath := "model-catalog/version.txt"

	modelsData, err := os.ReadFile(modelsPath)
	if err != nil {
		return fmt.Errorf("failed to read models.yaml: %w", err)
	}

	providersData, err := os.ReadFile(providersPath)
	if err != nil {
		return fmt.Errorf("failed to read providers.yaml: %w", err)
	}

	// Load version
	if versionData, err := os.ReadFile(versionPath); err == nil {
		s.cache.SetVersion(strings.TrimSpace(string(versionData)))
	}

	return s.cache.Refresh(modelsData, providersData)
}

// GetModelWhitelist returns a whitelist map for bootstrap validation
func (s *Service) GetModelWhitelist() map[string]map[string]struct{} {
	return s.cache.GetModelWhitelist()
}

// LoadCatalogFromPath loads catalog from a specific directory path
func (s *Service) LoadCatalogFromPath(catalogDir string) error {
	modelsPath := filepath.Join(catalogDir, "models.yaml")
	providersPath := filepath.Join(catalogDir, "providers.yaml")
	versionPath := filepath.Join(catalogDir, "version.txt")

	modelsData, err := os.ReadFile(modelsPath)
	if err != nil {
		return fmt.Errorf("failed to read models.yaml from %s: %w", catalogDir, err)
	}

	providersData, err := os.ReadFile(providersPath)
	if err != nil {
		return fmt.Errorf("failed to read providers.yaml from %s: %w", catalogDir, err)
	}

	// Load version
	if versionData, err := os.ReadFile(versionPath); err == nil {
		s.cache.SetVersion(strings.TrimSpace(string(versionData)))
	}

	s.source = "filesystem"
	logger.Debugf("catalog: loaded from directory: %s", catalogDir)

	return s.cache.Load(modelsData, providersData)
}
