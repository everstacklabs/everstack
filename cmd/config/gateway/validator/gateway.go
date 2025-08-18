package validator

import (
	"fmt"
	"strings"
)

// GatewayConfig represents the gateway configuration
type GatewayConfig struct {
	Models         []ModelConfig        `mapstructure:"models"`
	RateLimit      RateLimitConfig      `mapstructure:"rate_limit"`
	LoadBalancer   LoadBalancerConfig   `mapstructure:"load_balancer"`
	Memory         MemoryConfig         `mapstructure:"memory"`
	Capabilities   CapabilitiesConfig   `mapstructure:"capabilities"`
	Backup         BackupConfig         `mapstructure:"backup"`
	FileProcessing FileProcessingConfig `mapstructure:"file_processing"`
	Plugins        PluginsConfig        `mapstructure:"plugins"`
	Guardrails     GuardrailsConfig     `mapstructure:"guardrails"`
	Agents         AgentsConfig         `mapstructure:"agents"`
	EnableSSE      bool                 `mapstructure:"enable_sse"`
	SSE            SSEConfig            `mapstructure:"sse"`
}

// SSEConfig defines how SSE output should be framed.
type SSEConfig struct {
	DefaultFormat string     `mapstructure:"default_format"`
	Routes        []SSERoute `mapstructure:"routes"`
}

// SSERoute allows route-specific SSE format overrides.
type SSERoute struct {
	Path   string `mapstructure:"path"`
	Format string `mapstructure:"format"`
}

// RateLimitConfig represents gateway-level rate limiting
type RateLimitConfig struct {
	Enabled           bool   `mapstructure:"enabled"`
	RequestsPerMinute int    `mapstructure:"requests_per_minute"`
	Burst             int    `mapstructure:"burst"`
	KeySource         string `mapstructure:"key_source"`
}

// LoadBalancerConfig represents load balancing configuration
type LoadBalancerConfig struct {
	Enabled  bool           `mapstructure:"enabled"`
	Strategy string         `mapstructure:"strategy"`
	Weights  map[string]int `mapstructure:"weights"`
	Fallback FallbackConfig `mapstructure:"fallback"`
}

// FallbackConfig represents fallback configuration
type FallbackConfig struct {
	Enabled bool                   `mapstructure:"enabled"`
	Default FallbackModelConfig    `mapstructure:"default"`
	Factors []FallbackFactorConfig `mapstructure:"factors"`
}

// FallbackModelConfig represents a fallback model
type FallbackModelConfig struct {
	Enabled     bool    `mapstructure:"enabled"`
	Provider    string  `mapstructure:"provider"`
	Model       string  `mapstructure:"model"`
	MaxTokens   int     `mapstructure:"max_tokens"`
	Temperature float64 `mapstructure:"temperature"`
}

// FallbackFactorConfig represents a fallback factor
type FallbackFactorConfig struct {
	Name     string                   `mapstructure:"name"`
	Priority int                      `mapstructure:"priority"`
	Criteria []map[string]interface{} `mapstructure:"criteria"`
	Strategy string                   `mapstructure:"strategy"`
	Models   []FallbackModelConfig    `mapstructure:"models"`
}

// MemoryConfig represents memory store configuration
type MemoryConfig struct {
	Enabled   bool               `mapstructure:"enabled"`
	Type      string             `mapstructure:"type"`
	TTL       string             `mapstructure:"ttl"`
	MaxTokens int                `mapstructure:"max_tokens"`
	Redis     RedisMemoryConfig  `mapstructure:"redis"`
	Vector    VectorMemoryConfig `mapstructure:"vector"`
}

// RedisMemoryConfig represents Redis memory configuration
type RedisMemoryConfig struct {
	Address   string `mapstructure:"address"`
	Password  string `mapstructure:"password"`
	DB        int    `mapstructure:"db"`
	KeyPrefix string `mapstructure:"key_prefix"`
}

// VectorMemoryConfig represents vector database configuration
type VectorMemoryConfig struct {
	Type      string         `mapstructure:"type"`
	Dimension int            `mapstructure:"dimension"`
	Metric    string         `mapstructure:"metric"`
	Pinecone  PineconeConfig `mapstructure:"pinecone"`
	Weaviate  WeaviateConfig `mapstructure:"weaviate"`
}

// PineconeConfig represents Pinecone configuration
type PineconeConfig struct {
	APIKey      string `mapstructure:"api_key"`
	Environment string `mapstructure:"environment"`
	IndexName   string `mapstructure:"index_name"`
}

// WeaviateConfig represents Weaviate configuration
type WeaviateConfig struct {
	URL       string `mapstructure:"url"`
	APIKey    string `mapstructure:"api_key"`
	ClassName string `mapstructure:"class_name"`
}

// CapabilitiesConfig represents model capabilities configuration
type CapabilitiesConfig struct {
	FunctionCalling FunctionCallingConfig `mapstructure:"function_calling"`
}

// FunctionCallingConfig represents function calling configuration
type FunctionCallingConfig struct {
	Enabled   bool     `mapstructure:"enabled"`
	Providers []string `mapstructure:"providers"`
}

// FileProcessingConfig represents file processing configuration
type FileProcessingConfig struct {
	Enabled bool `mapstructure:"enabled"`
}

// PluginsConfig represents plugins configuration
type PluginsConfig struct {
	Enabled bool `mapstructure:"enabled"`
}

// GuardrailsConfig represents guardrails configuration
type GuardrailsConfig struct {
	Enabled bool `mapstructure:"enabled"`
}

// AgentsConfig represents agents configuration
type AgentsConfig struct {
	Enabled bool `mapstructure:"enabled"`
}

// LoadGatewayConfig validates user configuration against defaults
func LoadGatewayConfig(userConfig *Config, defaults *DefaultConfigs) (*GatewayConfig, error) {
	// Validate that user provided gateway configuration
	if userConfig.Gateway == nil {
		return nil, fmt.Errorf("gateway configuration is required in gateway.yaml")
	}

	// Load the embedded defaults to use as validation reference
	var defaultModelsConfig ModelsConfig
	if len(defaults.Models) > 0 {
		if err := loadYAMLIntoStruct(defaults.Models, &defaultModelsConfig); err != nil {
			return nil, fmt.Errorf("failed to load models defaults for validation: %w", err)
		}
	}

	// Validate the user's gateway configuration against defaults
	if err := validateGatewayConfigAgainstDefaults(*userConfig.Gateway, defaultModelsConfig); err != nil {
		return nil, fmt.Errorf("gateway configuration validation failed: %w", err)
	}

	// Validate the configuration structure
	if err := userConfig.Gateway.Validate(); err != nil {
		return nil, fmt.Errorf("invalid gateway config: %w", err)
	}

	// Merge SSE routes from defaults (users cannot override routes; only toggle enablement)
	if defaults != nil && len(defaults.Gateway) > 0 {
		if def, err := ParseGatewayDefaults(defaults.Gateway); err == nil && def != nil {
			userConfig.Gateway.SSE.Routes = def.SSE.Routes
			if userConfig.Gateway.SSE.DefaultFormat == "" && def.SSE.DefaultFormat != "" {
				userConfig.Gateway.SSE.DefaultFormat = def.SSE.DefaultFormat
			}
		}
	}

	return userConfig.Gateway, nil
}

// ParseGatewayDefaults parses gateway defaults bytes into a GatewayConfig (SSE subset used)
func ParseGatewayDefaults(data []byte) (*GatewayConfig, error) {
	var cfg GatewayConfig
	if err := loadYAMLIntoStruct(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// validateGatewayConfigAgainstDefaults validates user config against default specifications
func validateGatewayConfigAgainstDefaults(userConfig GatewayConfig, defaultModelsConfig ModelsConfig) error {
	var errors []string

	// Validate models against whitelist
	for i, model := range userConfig.Models {
		if err := validateModelAgainstDefaults(model, defaultModelsConfig); err != nil {
			errors = append(errors, fmt.Sprintf("model[%d]: %s", i, err.Error()))
		}
	}

	// Validate rate limiting configuration
	if userConfig.RateLimit.Enabled {
		if userConfig.RateLimit.RequestsPerMinute <= 0 {
			errors = append(errors, "gateway rate_limit.requests_per_minute must be > 0")
		}
		if userConfig.RateLimit.Burst <= 0 {
			errors = append(errors, "gateway rate_limit.burst must be > 0")
		}
		if userConfig.RateLimit.KeySource == "" {
			errors = append(errors, "gateway rate_limit.key_source is required when rate limiting is enabled")
		}
	}

	// Validate load balancer configuration
	if userConfig.LoadBalancer.Enabled {
		if userConfig.LoadBalancer.Strategy == "" {
			errors = append(errors, "load_balancer.strategy is required when load balancer is enabled")
		}
		if len(userConfig.LoadBalancer.Weights) == 0 {
			errors = append(errors, "load_balancer.weights must be specified when load balancer is enabled")
		}
	}

	// Validate memory configuration
	if userConfig.Memory.Enabled {
		if userConfig.Memory.Type == "" {
			errors = append(errors, "memory.type is required when memory is enabled")
		}
		if userConfig.Memory.MaxTokens <= 0 {
			errors = append(errors, "memory.max_tokens must be > 0")
		}
		if userConfig.Memory.TTL == "" {
			errors = append(errors, "memory.ttl is required when memory is enabled")
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("validation errors: %s", strings.Join(errors, "; "))
	}

	return nil
}

// Validate validates the GatewayConfig
func (g *GatewayConfig) Validate() error {
	var errors []string

	// Validate models
	if len(g.Models) == 0 {
		errors = append(errors, "at least one model must be configured")
	}

	for i, model := range g.Models {
		if err := model.Validate(); err != nil {
			errors = append(errors, fmt.Sprintf("model[%d]: %s", i, err.Error()))
		}
	}

	// Validate rate limit
	if g.RateLimit.Enabled {
		if g.RateLimit.RequestsPerMinute <= 0 {
			errors = append(errors, "rate_limit.requests_per_minute must be > 0")
		}
		if g.RateLimit.Burst <= 0 {
			errors = append(errors, "rate_limit.burst must be > 0")
		}
		if g.RateLimit.KeySource == "" {
			errors = append(errors, "rate_limit.key_source is required when rate limiting is enabled")
		}
	}

	// Validate load balancer
	if g.LoadBalancer.Enabled {
		if g.LoadBalancer.Strategy == "" {
			errors = append(errors, "load_balancer.strategy is required when load balancer is enabled")
		}
	}

	// Validate memory
	if g.Memory.Enabled {
		if g.Memory.Type == "" {
			errors = append(errors, "memory.type is required when memory is enabled")
		}
		if g.Memory.MaxTokens <= 0 {
			errors = append(errors, "memory.max_tokens must be > 0")
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("gateway validation errors: %s", strings.Join(errors, "; "))
	}

	return nil
}
