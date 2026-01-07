package config

import (
	"bytes"
	"os"
	"strings"

	"github.com/spf13/viper"
)

// Global embedded defaults (set by cmd/everstack.go)
var embeddedServicesDefaults []byte

// SetEmbeddedDefaults sets the embedded services configuration defaults.
// This should be called early in the application startup (from cmd/everstack.go).
func SetEmbeddedDefaults(defaults []byte) {
	embeddedServicesDefaults = defaults
}

type SecurityPolicy struct {
	BypassServices []string `mapstructure:"bypass_services" yaml:"bypass_services"`
	BypassPrefixes []string `mapstructure:"bypass_prefixes" yaml:"bypass_prefixes"`
}

type SecurityConfig struct {
	Policy SecurityPolicy `mapstructure:"policy" yaml:"policy"`
	M2M    M2MConfig      `mapstructure:"m2m" yaml:"m2m"`
}

type M2MConfig struct {
	// Enabled controls whether M2M validation is active
	Enabled bool `mapstructure:"enabled" yaml:"enabled"`

	// Provider specifies the M2M provider type: "simple" or "oidc"
	// Default: "simple" for backward compatibility
	Provider string `mapstructure:"provider" yaml:"provider"`

	// Simple contains configuration for the simple JWT provider
	Simple M2MSimpleConfig `mapstructure:"simple" yaml:"simple"`
}

// M2MSimpleConfig configures the simple JWT provider (self-contained, no external deps).
type M2MSimpleConfig struct {
	// SigningKey is the HMAC-SHA256 signing key (must be 32+ bytes, base64 encoded)
	SigningKey string `mapstructure:"signing_key" yaml:"signing_key"`

	// Issuer is the token issuer claim (default: "everstack")
	Issuer string `mapstructure:"issuer" yaml:"issuer"`

	// Audience is the expected audience claim (default: "everstack-services")
	Audience string `mapstructure:"audience" yaml:"audience"`

	// TokenTTL is how long tokens are valid (default: "5m")
	TokenTTL string `mapstructure:"token_ttl" yaml:"token_ttl"`
}

type Services struct {
	Security SecurityConfig `mapstructure:"security" yaml:"security"`
	Auth     AuthConfig     `mapstructure:"auth" yaml:"auth"`
}

type ServicesConfig struct {

	// Root-level configs (new format)
	Security SecurityConfig `mapstructure:"security" yaml:"security"`

	Services Services `mapstructure:"services" yaml:"services"`
}

func Load(path string) (*ServicesConfig, error) {
	vp := viper.New()
	vp.SetConfigType("yaml")

	// 1. First, load embedded defaults if available (baked into binary)
	if len(embeddedServicesDefaults) > 0 {
		if err := vp.ReadConfig(bytes.NewReader(embeddedServicesDefaults)); err != nil {
			return nil, err
		}
	}

	// 2. Merge local.yaml if exists (for dev overrides, gitignored)
	localConfigPaths := []string{
		"cmd/config/local.yaml", // When running from project root
		"config/local.yaml",     // Alternative location
	}
	for _, localPath := range localConfigPaths {
		if _, err := os.Stat(localPath); err == nil {
			vp.SetConfigFile(localPath)
			_ = vp.MergeInConfig()
			break
		}
	}

	// 3. Merge user config file (if specified or found)
	if strings.TrimSpace(path) == "" {
		path = defaultPath()
	}
	if path != "" {
		vp.SetConfigFile(path)
		// Don't fail if file doesn't exist - embedded defaults are sufficient
		_ = vp.MergeInConfig()
	}

	vp.AutomaticEnv()
	vp.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	// Explicitly bind environment variables for nested structs
	// Viper's AutomaticEnv doesn't automatically bind nested fields

	// Merge into global Viper so policy.FromGlobal() can access bypass rules
	globalViper := viper.GetViper()
	for _, key := range vp.AllKeys() {
		globalViper.Set(key, vp.Get(key))
	}

	var out ServicesConfig
	if err := vp.Unmarshal(&out); err != nil {
		return nil, err
	}

	// 3. Copy root-level security to legacy path if legacy is empty
	if out.Services.Security.Policy.BypassServices == nil && out.Security.Policy.BypassServices != nil {
		out.Services.Security = out.Security
	}

	return &out, nil
}

// defaultPath returns the path to an optional external config file.
// The external file is NOT required - embedded defaults are sufficient.
// This allows users to provide custom overrides if needed.
func defaultPath() string {
	// Check common locations for optional override file
	candidates := []string{
		"cmd/config/local.yaml",       // New location (dev overrides)
		"services/config/config.yaml", // Legacy location (for license service)
	}
	for _, cand := range candidates {
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	// Return empty - no external config found, embedded defaults will be used
	return ""
}
