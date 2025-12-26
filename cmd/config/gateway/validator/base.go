package validator

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/drone/envsubst"
	"github.com/everstacklabs/everstack/internal/api/grpc/mferrors"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/spf13/viper"
)

// Config represents the main gateway configuration
type Config struct {
	Server        *ServerConfig        `mapstructure:"server"`
	SecretManager *SecretManagerConfig `mapstructure:"secret_manager"`
	Database      *DatabaseConfig      `mapstructure:"database"`
	Cache         *CacheConfig         `mapstructure:"cache"`
	Gateway       *GatewayConfig       `mapstructure:"gateway"`
	Backup        *BackupConfig        `mapstructure:"backup"`
	Alerts        *AlertsConfig        `mapstructure:"alerts"`
	Features      *FeaturesConfig      `mapstructure:"features"`
}

// DefaultConfigs holds all default configurations as raw data
// These will be loaded individually as needed
type DefaultConfigs struct {
	Server     []byte
	Models     []byte
	Providers  []byte
	Guardrails []byte
	Alerts     []byte
	Agents     []byte
	Gateway    []byte
}

// LoadConfig loads the main configuration file
func LoadConfig(configPath string) (*Config, error) {
	// Read file and expand ${VAR} using process environment
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}
	expanded, err := envsubst.EvalEnv(string(data))
	if err != nil {
		return nil, fmt.Errorf("failed to expand environment variables in config: %w", err)
	}

	// Parse expanded YAML with isolated Viper that still honors MF_* overrides
	v := viper.New()
	v.SetConfigType("yaml")
	v.SetEnvPrefix("MF")
	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	if err := v.ReadConfig(strings.NewReader(expanded)); err != nil {
		return nil, fmt.Errorf("failed to read expanded config: %w", err)
	}

	var config Config
	if err := v.Unmarshal(&config); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	return &config, nil
}

// LoadDefaultConfigs loads all default configuration files as raw bytes
func LoadDefaultConfigs() (*DefaultConfigs, error) {
	defaults := &DefaultConfigs{}

	// Load server defaults
	if data, err := loadDefaultFileBytes("defaults/server.yaml"); err != nil {
		return nil, fmt.Errorf("failed to load server defaults: %w", err)
	} else {
		defaults.Server = data
	}

	// Load models and providers from model-catalog (source of truth)
	// This uses the new hierarchical structure with fallback to legacy flat files
	modelsData, providersData, err := LoadModelsAndProvidersDefaults()
	if err != nil {
		return nil, mferrors.MFToConnectError(fmt.Errorf("failed to load models/providers catalog: %w", err))
	}
	defaults.Models = modelsData
	defaults.Providers = providersData

	// Load guardrails defaults
	if data, err := loadDefaultFileBytes("defaults/guardrails.yaml"); err != nil {
		return nil, mferrors.MFToConnectError(fmt.Errorf("failed to load guardrails defaults: %w", err))
	} else {
		defaults.Guardrails = data
	}

	// Load alerts defaults
	if data, err := loadDefaultFileBytes("defaults/alerts.yaml"); err != nil {
		return nil, mferrors.MFToConnectError(fmt.Errorf("failed to load alerts defaults: %w", err))
	} else {
		defaults.Alerts = data
	}

	// Load agents defaults (optional)
	if data, err := loadDefaultFileBytes("defaults/agents.yaml"); err != nil {
		// Agents file is optional, so we don't return an error
		logger.Warnf("Warning: agents.yaml not found, skipping: %v", err)
	} else {
		defaults.Agents = data
	}

	// Load gateway defaults (optional; used for SSE routes)
	if data, err := loadDefaultFileBytes("defaults/gateway.yaml"); err != nil {
		logger.Warnf("Warning: gateway.yaml not found, skipping: %v", err)
	} else {
		defaults.Gateway = data
	}

	return defaults, nil
}

// loadDefaultFileBytes loads a single default configuration file as raw bytes
func loadDefaultFileBytes(filepath string) ([]byte, error) {
	// Check if file exists
	if _, err := os.Stat(filepath); os.IsNotExist(err) {
		return nil, fmt.Errorf("file not found: %s", filepath)
	}

	// Read file as bytes
	data, err := os.ReadFile(filepath)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", filepath, err)
	}

	return data, nil
}

// LoadYAMLIntoStruct loads YAML bytes into a struct (exported for use by other packages)
func LoadYAMLIntoStruct(data []byte, target interface{}) error {
	v := viper.New()
	v.SetConfigType("yaml")

	if err := v.ReadConfig(strings.NewReader(string(data))); err != nil {
		return fmt.Errorf("failed to read YAML: %w", err)
	}

	if err := v.Unmarshal(target); err != nil {
		return fmt.Errorf("failed to unmarshal YAML: %w", err)
	}

	return nil
}

// loadYAMLIntoStruct is kept for backward compatibility within the package
func loadYAMLIntoStruct(data []byte, target interface{}) error {
	return LoadYAMLIntoStruct(data, target)
}

// LoadDefaultConfigsWithRetry loads default configurations with retry logic
func LoadDefaultConfigsWithRetry(maxRetries int) (*DefaultConfigs, error) {
	var lastErr error

	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			// Wait before retry with exponential backoff
			backoff := time.Duration(attempt) * time.Second
			time.Sleep(backoff)
		}

		defaults, err := LoadDefaultConfigs()
		if err == nil {
			return defaults, nil
		}

		lastErr = err
		fmt.Printf("Attempt %d failed: %v\n", attempt+1, err)
	}

	return nil, fmt.Errorf("failed to load default configs after %d attempts: %w", maxRetries+1, lastErr)
}

// LoadModelsAndProvidersDefaults loads only models and providers from model-catalog (source of truth)
// It first tries the new hierarchical directory structure, then falls back to legacy flat files
func LoadModelsAndProvidersDefaults() (models []byte, providers []byte, err error) {
	// Try multiple catalog paths (for different run locations)
	catalogPaths := []string{
		"model-catalog",
		"../model-catalog",
	}

	// First, try loading from the new hierarchical structure (providers/ directory)
	for _, catalogPath := range catalogPaths {
		providersDir := catalogPath + "/providers"
		if _, statErr := os.Stat(providersDir); statErr == nil {
			modelsData, providersData, loadErr := LoadCatalogFromDirectory(catalogPath)
			if loadErr == nil {
				return modelsData, providersData, nil
			}
			// Log but don't fail - try fallback
			fmt.Printf("Warning: failed to load from hierarchical catalog: %v\n", loadErr)
		}
	}

	// Fallback to legacy flat file structure for backward compatibility
	modelsPaths := []string{
		"model-catalog/models.yaml",
		"../model-catalog/models.yaml",
	}
	providersPaths := []string{
		"model-catalog/providers.yaml",
		"../model-catalog/providers.yaml",
	}

	var modelsData []byte
	var modelsErr error
	for _, path := range modelsPaths {
		modelsData, modelsErr = loadDefaultFileBytes(path)
		if modelsErr == nil {
			break
		}
	}
	if modelsErr != nil {
		return nil, nil, fmt.Errorf("failed to load models defaults (tried hierarchical and legacy %v): %w", modelsPaths, modelsErr)
	}

	var providersData []byte
	var providersErr error
	for _, path := range providersPaths {
		providersData, providersErr = loadDefaultFileBytes(path)
		if providersErr == nil {
			break
		}
	}
	if providersErr != nil {
		return nil, nil, fmt.Errorf("failed to load providers defaults (tried hierarchical and legacy %v): %w", providersPaths, providersErr)
	}

	return modelsData, providersData, nil
}

// ValidateDefaultConfigs validates that all required default files are present
func ValidateDefaultConfigs(defaults *DefaultConfigs) error {
	var errors []string

	// Check for required sections
	if len(defaults.Server) == 0 {
		errors = append(errors, "missing server configuration")
	}
	if len(defaults.Models) == 0 {
		errors = append(errors, "missing models configuration")
	}
	if len(defaults.Providers) == 0 {
		errors = append(errors, "missing providers configuration")
	}
	if len(defaults.Guardrails) == 0 {
		errors = append(errors, "missing guardrails configuration")
	}
	if len(defaults.Alerts) == 0 {
		errors = append(errors, "missing alerts configuration")
	}

	if len(errors) > 0 {
		return fmt.Errorf("validation errors: %v", errors)
	}

	return nil
}
