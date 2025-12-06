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
}

type Services struct {
	Security SecurityConfig `mapstructure:"security" yaml:"security"`
}

type ServicesConfig struct {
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

	if strings.TrimSpace(path) == "" {
		path = defaultPath()
	}
	vp.SetConfigFile(path)
	// Don't fail if file doesn't exist - embedded defaults are sufficient
	_ = vp.MergeInConfig()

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
	return &out, nil
}

func defaultPath() string {
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
}
