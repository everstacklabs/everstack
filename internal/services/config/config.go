package config

import (
	"os"
	"strings"

	"github.com/spf13/viper"
)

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
	if strings.TrimSpace(path) == "" {
		path = defaultPath()
	}
	vp.SetConfigFile(path)

	vp.AutomaticEnv()
	vp.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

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
