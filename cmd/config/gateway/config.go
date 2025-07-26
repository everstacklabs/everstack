package gateway

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/idgenerator"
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
}

// LoadConfig loads the main configuration file
func LoadConfig(configPath string) (*Config, error) {
	// Load main configuration
	viper.SetConfigFile(configPath)
	viper.SetConfigType("yaml")

	// Set environment variable prefix
	viper.SetEnvPrefix("MF")
	viper.AutomaticEnv()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	if err := viper.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	// Parse main configuration
	var config Config
	if err := viper.Unmarshal(&config); err != nil {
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

	// Load models defaults
	if data, err := loadDefaultFileBytes("defaults/models.yaml"); err != nil {
		return nil, fmt.Errorf("failed to load models defaults: %w", err)
	} else {
		defaults.Models = data
	}

	// Load providers defaults
	if data, err := loadDefaultFileBytes("defaults/providers.yaml"); err != nil {
		return nil, fmt.Errorf("failed to load providers defaults: %w", err)
	} else {
		defaults.Providers = data
	}

	// Load guardrails defaults
	if data, err := loadDefaultFileBytes("defaults/guardrails.yaml"); err != nil {
		return nil, fmt.Errorf("failed to load guardrails defaults: %w", err)
	} else {
		defaults.Guardrails = data
	}

	// Load alerts defaults
	if data, err := loadDefaultFileBytes("defaults/alerts.yaml"); err != nil {
		return nil, fmt.Errorf("failed to load alerts defaults: %w", err)
	} else {
		defaults.Alerts = data
	}

	// Load agents defaults (optional)
	if data, err := loadDefaultFileBytes("defaults/agents.yaml"); err != nil {
		// Agents file is optional, so we don't return an error
		fmt.Printf("Warning: agents.yaml not found, skipping: %v\n", err)
	} else {
		defaults.Agents = data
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

// LoadServerConfig validates user configuration against defaults
func LoadServerConfig(userConfig *Config, defaults *DefaultConfigs) (*ServerConfig, error) {
	// Validate that user provided server configuration
	if userConfig.Server == nil {
		return nil, fmt.Errorf("server configuration is required in gateway.yaml")
	}

	// Load the embedded defaults to use as validation reference
	var defaultServerConfig ServerConfig
	if len(defaults.Server) > 0 {
		if err := loadYAMLIntoStruct(defaults.Server, &defaultServerConfig); err != nil {
			return nil, fmt.Errorf("failed to load server defaults for validation: %w", err)
		}
	}

	// Validate the user's server configuration
	if err := validateServerConfigAgainstDefaults(*userConfig.Server, defaultServerConfig); err != nil {
		return nil, fmt.Errorf("server configuration validation failed: %w", err)
	}

	// Validate the configuration structure
	if err := userConfig.Server.Validate(); err != nil {
		return nil, fmt.Errorf("invalid server config: %w", err)
	}

	return userConfig.Server, nil
}

// validateServerConfigAgainstDefaults validates user config against default specifications
func validateServerConfigAgainstDefaults(userConfig ServerConfig, defaultConfig ServerConfig) error {
	var errors []string

	// Validate port configuration
	if userConfig.Config.Port <= 0 || userConfig.Config.Port > 65535 {
		errors = append(errors, fmt.Sprintf("invalid server port: %d (must be between 1-65535)", userConfig.Config.Port))
	}

	// Validate TLS configuration if enabled
	if userConfig.TLS.Enabled {
		if userConfig.TLS.CertPath == "" && userConfig.TLS.Cert == "" {
			errors = append(errors, "TLS is enabled but no certificate provided (cert_path or cert required)")
		}
		if userConfig.TLS.KeyPath == "" && userConfig.TLS.Key == "" {
			errors = append(errors, "TLS is enabled but no private key provided (key_path or key required)")
		}
	}

	// Validate CORS configuration if enabled
	if userConfig.CORS.Enabled {
		if len(userConfig.CORS.AllowedOrigins) == 0 {
			errors = append(errors, "CORS is enabled but no allowed origins specified")
		}
		if len(userConfig.CORS.AllowedMethods) == 0 {
			errors = append(errors, "CORS is enabled but no allowed methods specified")
		}
	}

	// Validate metrics configuration if enabled
	if userConfig.Metrics.Enabled {
		if userConfig.Metrics.Port <= 0 || userConfig.Metrics.Port > 65535 {
			errors = append(errors, fmt.Sprintf("invalid metrics port: %d (must be between 1-65535)", userConfig.Metrics.Port))
		}
	}

	// Validate tracing configuration if enabled
	if userConfig.Tracing.Enabled {
		if userConfig.Tracing.OTEL.Endpoint == "" {
			errors = append(errors, "tracing is enabled but no OTEL endpoint specified")
		}
		if userConfig.Tracing.Fraction < 0 || userConfig.Tracing.Fraction > 1 {
			errors = append(errors, fmt.Sprintf("invalid tracing fraction: %f (must be between 0-1)", userConfig.Tracing.Fraction))
		}
	}

	// Validate telemetry configuration
	if userConfig.Telemetry.Endpoint == "" {
		// Only require telemetry endpoint if telemetry types are specified
		if len(userConfig.Telemetry.Types) > 0 {
			errors = append(errors, "telemetry types specified but no endpoint provided")
		}
	}

	// Validate custom headers configuration if enabled
	if userConfig.CustomHeaders.Enabled {
		if len(userConfig.CustomHeaders.Headers) == 0 {
			errors = append(errors, "custom headers is enabled but no headers specified")
		}
	}

	// Validate quotas configuration if enabled
	if userConfig.Quotas.Access.Enabled {
		if userConfig.Quotas.Access.MinFrequency == "" {
			errors = append(errors, "access quotas enabled but min_frequency not specified")
		}
		if userConfig.Quotas.Access.MaxBulkSize <= 0 {
			errors = append(errors, fmt.Sprintf("invalid access quota max_bulk_size: %d (must be > 0)", userConfig.Quotas.Access.MaxBulkSize))
		}
	}

	if userConfig.Quotas.Execution.Enabled {
		if userConfig.Quotas.Execution.MinFrequency == "" {
			errors = append(errors, "execution quotas enabled but min_frequency not specified")
		}
		if userConfig.Quotas.Execution.MaxBulkSize <= 0 {
			errors = append(errors, fmt.Sprintf("invalid execution quota max_bulk_size: %d (must be > 0)", userConfig.Quotas.Execution.MaxBulkSize))
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("validation errors: %s", strings.Join(errors, "; "))
	}

	return nil
}

// LoadModelsConfig validates user configuration against defaults
func LoadModelsConfig(userConfig *Config, defaults *DefaultConfigs) (*ModelsConfig, error) {
	// Validate that user provided models configuration
	if userConfig.Gateway == nil || userConfig.Gateway.Models == nil {
		return nil, fmt.Errorf("models configuration is required in gateway.yaml")
	}

	// Load the embedded defaults to use as validation reference
	var defaultModelsConfig ModelsConfig
	if len(defaults.Models) > 0 {
		if err := loadYAMLIntoStruct(defaults.Models, &defaultModelsConfig); err != nil {
			return nil, fmt.Errorf("failed to load models defaults for validation: %w", err)
		}
	}

	// TODO: Implement models validation against defaults
	// For now, just return the defaults
	return &defaultModelsConfig, nil
}

// loadYAMLIntoStruct loads YAML bytes into a struct
func loadYAMLIntoStruct(data []byte, target interface{}) error {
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

// ModelsConfig represents the models configuration from defaults
type ModelsConfig struct {
	Providers map[string]ProviderConfig `mapstructure:"providers"`
}

// ProviderConfig represents a provider configuration
type ProviderConfig struct {
	Name   string         `mapstructure:"name"`
	Models []DefaultModel `mapstructure:"models"`
}

// DefaultModel represents a model in the defaults
type DefaultModel struct {
	Name         string   `mapstructure:"name"`
	DisplayName  string   `mapstructure:"display_name"`
	MaxTokens    int      `mapstructure:"max_tokens"`
	InputCost    float64  `mapstructure:"input_cost_per_1k"`
	OutputCost   float64  `mapstructure:"output_cost_per_1k"`
	Capabilities []string `mapstructure:"capabilities"`
	Status       string   `mapstructure:"status"`
}

// Server configuration structs - these are ready to use
type ServerConfig struct {
	Config        ServerConfigConfig  `mapstructure:"config"`
	Log           *logger.Config      // Will be *logger.Config when logger is implemented
	Metrics       MetricsConfig       `mapstructure:"metrics"`
	Tracing       TracingConfig       `mapstructure:"tracing"`
	Telemetry     TelemetryConfig     `mapstructure:"telemetry"`
	TLS           TLSConfig           `mapstructure:"tls"`
	CORS          CORSConfig          `mapstructure:"cors"`
	CustomHeaders CustomHeadersConfig `mapstructure:"custom_headers"`
	Quotas        QuotasConfig        `mapstructure:"quotas"`
	Machine       *idgenerator.Config // Will be *idgenerator.Config when idgenerator is implemented
}

func (s *ServerConfig) Validate() error {
	if s.Config.Port <= 0 || s.Config.Port > 65535 {
		return fmt.Errorf("invalid server port: %d", s.Config.Port)
	}
	return nil
}

type ServerConfigConfig struct {
	Port           int    `mapstructure:"port"`
	ExternalPort   int    `mapstructure:"external_port"`
	ExternalDomain string `mapstructure:"external_domain"`
	ExternalSecure bool   `mapstructure:"external_secure"`
}

type MetricsConfig struct {
	Type     string `mapstructure:"type"`
	Enabled  bool   `mapstructure:"enabled"`
	Port     int    `mapstructure:"port"`
	Path     string `mapstructure:"path"`
	Interval string `mapstructure:"interval"`
}

type TracingConfig struct {
	Type     string     `mapstructure:"type"`
	Fraction float64    `mapstructure:"fraction"`
	Enabled  bool       `mapstructure:"enabled"`
	OTEL     OtelConfig `mapstructure:"otel"`
}

type OtelConfig struct {
	Endpoint       string        `mapstructure:"endpoint"`
	ServiceName    string        `mapstructure:"service_name"`
	ServiceVersion string        `mapstructure:"service_version"`
	Timeout        string        `mapstructure:"timeout"`
	Retry          RetryConfig   `mapstructure:"retry"`
	TLS            OtelTLSConfig `mapstructure:"tls"`
}

type RetryConfig struct {
	Enabled         bool   `mapstructure:"enabled"`
	MaxAttempts     int    `mapstructure:"max_attempts"`
	BackoffDuration string `mapstructure:"backoff_duration"`
}

type OtelTLSConfig struct {
	Enabled            bool   `mapstructure:"enabled"`
	CACert             string `mapstructure:"ca_cert"`
	ClientCert         string `mapstructure:"client_cert"`
	ClientKey          string `mapstructure:"client_key"`
	InsecureSkipVerify bool   `mapstructure:"insecure_skip_verify"`
}

type TelemetryConfig struct {
	Endpoint string      `mapstructure:"endpoint"`
	Types    []string    `mapstructure:"types"`
	Batch    BatchConfig `mapstructure:"batch"`
}

type BatchConfig struct {
	Enabled  bool   `mapstructure:"enabled"`
	MaxSize  int    `mapstructure:"max_size"`
	Interval string `mapstructure:"interval"`
}

type TLSConfig struct {
	Enabled    bool   `mapstructure:"enabled"`
	KeyPath    string `mapstructure:"key_path"`
	Key        string `mapstructure:"key"`
	CertPath   string `mapstructure:"cert_path"`
	Cert       string `mapstructure:"cert"`
	CACert     string `mapstructure:"ca_cert"`
	MinVersion string `mapstructure:"min_version"`
	MaxVersion string `mapstructure:"max_version"`
}

type CORSConfig struct {
	Enabled          bool     `mapstructure:"enabled"`
	AllowedOrigins   []string `mapstructure:"allowed_origins"`
	AllowedMethods   []string `mapstructure:"allowed_methods"`
	AllowedHeaders   []string `mapstructure:"allowed_headers"`
	ExposedHeaders   []string `mapstructure:"exposed_headers"`
	AllowCredentials bool     `mapstructure:"allow_credentials"`
	MaxAge           string   `mapstructure:"max_age"`
}

type CustomHeadersConfig struct {
	Enabled bool                `mapstructure:"enabled"`
	Headers []map[string]string `mapstructure:"headers"`
}

type QuotasConfig struct {
	Access    QuotaAccessConfig    `mapstructure:"access"`
	Execution QuotaExecutionConfig `mapstructure:"execution"`
}

type QuotaAccessConfig struct {
	Enabled               bool   `mapstructure:"enabled"`
	MinFrequency          string `mapstructure:"min_frequency"`
	MaxBulkSize           int    `mapstructure:"max_bulk_size"`
	ExhaustedCookieKey    string `mapstructure:"exhausted_cookie_key"`
	ExhaustedCookieMaxAge string `mapstructure:"exhausted_cookie_max_age"`
}

type QuotaExecutionConfig struct {
	Enabled      bool   `mapstructure:"enabled"`
	MinFrequency string `mapstructure:"min_frequency"`
	MaxBulkSize  int    `mapstructure:"max_bulk_size"`
}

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
}

// ModelConfig represents a single model configuration
type ModelConfig struct {
	Provider         string               `mapstructure:"provider"`
	Model            []string             `mapstructure:"model"`
	APIKey           string               `mapstructure:"api_key"`
	BaseURL          string               `mapstructure:"base_url"`
	MaxTokens        int                  `mapstructure:"max_tokens"`
	Temperature      float64              `mapstructure:"temperature"`
	TopP             float64              `mapstructure:"top_p"`
	FrequencyPenalty float64              `mapstructure:"frequency_penalty"`
	PresencePenalty  float64              `mapstructure:"presence_penalty"`
	Stop             []string             `mapstructure:"stop"`
	RateLimit        ModelRateLimitConfig `mapstructure:"rate_limit"`
}

// ModelRateLimitConfig represents rate limiting for a specific model
type ModelRateLimitConfig struct {
	Enabled           bool   `mapstructure:"enabled"`
	RequestsPerMinute int    `mapstructure:"requests_per_minute"`
	Burst             int    `mapstructure:"burst"`
	KeySource         string `mapstructure:"key_source"`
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

// Placeholder structs for other components - these will be implemented as needed
type SecretManagerConfig struct{}
type DatabaseConfig struct{}
type CacheConfig struct{}
type BackupConfig struct{}
type AlertsConfig struct{}
type FeaturesConfig struct{}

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

// Validate validates the ModelConfig
func (m *ModelConfig) Validate() error {
	var errors []string

	if m.Provider == "" {
		errors = append(errors, "provider is required")
	}
	if len(m.Model) == 0 {
		errors = append(errors, "model is required")
	}
	if m.APIKey == "" {
		errors = append(errors, "api_key is required")
	}
	if m.BaseURL == "" {
		errors = append(errors, "base_url is required")
	}
	if m.MaxTokens <= 0 {
		errors = append(errors, "max_tokens must be > 0")
	}
	if m.Temperature < 0 || m.Temperature > 2 {
		errors = append(errors, "temperature must be between 0 and 2")
	}
	if m.TopP < 0 || m.TopP > 1 {
		errors = append(errors, "top_p must be between 0 and 1")
	}

	// Validate rate limit
	if m.RateLimit.Enabled {
		if m.RateLimit.RequestsPerMinute <= 0 {
			errors = append(errors, "rate_limit.requests_per_minute must be > 0")
		}
		if m.RateLimit.Burst <= 0 {
			errors = append(errors, "rate_limit.burst must be > 0")
		}
		if m.RateLimit.KeySource == "" {
			errors = append(errors, "rate_limit.key_source is required when rate limiting is enabled")
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("model validation errors: %s", strings.Join(errors, "; "))
	}

	return nil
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

	return userConfig.Gateway, nil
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

// validateModelAgainstDefaults validates a single model against the whitelist
func validateModelAgainstDefaults(model ModelConfig, defaultModelsConfig ModelsConfig) error {
	var errors []string

	// Check if provider exists in defaults
	providerFound := false
	for providerKey, defaultProvider := range defaultModelsConfig.Providers {
		if providerKey == model.Provider {
			providerFound = true

			// Check each model in the array
			for _, modelName := range model.Model {
				modelFound := false
				for _, defaultModel := range defaultProvider.Models {
					if defaultModel.Name == modelName {
						modelFound = true

						// Validate max_tokens against default
						if model.MaxTokens > defaultModel.MaxTokens {
							errors = append(errors, fmt.Sprintf("max_tokens %d exceeds maximum allowed %d for model %s",
								model.MaxTokens, defaultModel.MaxTokens, modelName))
						}
						break
					}
				}

				if !modelFound {
					errors = append(errors, fmt.Sprintf("model '%s' is not in the whitelist for provider '%s'",
						modelName, model.Provider))
				}
			}
			break
		}
	}

	if !providerFound {
		errors = append(errors, fmt.Sprintf("provider '%s' is not in the whitelist", model.Provider))
	}

	if len(errors) > 0 {
		return fmt.Errorf("model validation errors: %s", strings.Join(errors, "; "))
	}

	return nil
}
