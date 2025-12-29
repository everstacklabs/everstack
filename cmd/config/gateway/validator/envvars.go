package validator

import (
	"github.com/spf13/viper"
)

// EnvVar represents a single environment variable binding
type EnvVar struct {
	// ConfigKey is the dot-notation key in the config (e.g., "database.mode")
	ConfigKey string
	EnvName   string
	// Description documents what this env var controls
	Description string
	// Required indicates if this env var is mandatory (for documentation purposes)
	Required bool
	// DefaultValue is the default if not set (for documentation purposes)
	DefaultValue string
}

var EnvVarRegistry = []EnvVar{
	// ==========================================================================
	// Database Configuration
	// ==========================================================================
	{
		ConfigKey:    "database.mode",
		Description:  "Database mode: 'single' (Postgres only) or 'hybrid' (Postgres + ClickHouse)",
		DefaultValue: "single",
	},
	{
		ConfigKey:    "database.type",
		Description:  "Primary database type: 'postgres', 'clickhouse', or 'memory'",
		DefaultValue: "postgres",
	},
	{
		ConfigKey:   "database.postgres.dsn",
		Description: "PostgreSQL connection DSN (e.g., postgres://user:pass@host:5432/dbname?sslmode=disable)",
	},
	{
		ConfigKey:   "database.clickhouse.dsn",
		Description: "ClickHouse connection DSN (e.g., clickhouse://user:pass@host:9000/dbname)",
	},

	// ==========================================================================
	// Server Configuration
	// ==========================================================================
	{
		ConfigKey:    "server.config.port",
		Description:  "HTTP server port",
		DefaultValue: "8089",
	},
	{
		ConfigKey:    "server.config.external_domain",
		Description:  "External domain for the server (e.g., api.example.com)",
		DefaultValue: "",
	},
	{
		ConfigKey:    "server.config.external_secure",
		Description:  "Whether external connections use HTTPS",
		DefaultValue: "false",
	},

	// ==========================================================================
	// Cache Configuration
	// ==========================================================================
	{
		ConfigKey:    "cache.enabled",
		Description:  "Enable caching",
		DefaultValue: "true",
	},
	{
		ConfigKey:    "cache.type",
		Description:  "Cache backend type: 'memory' or 'redis'",
		DefaultValue: "memory",
	},
	{
		ConfigKey:   "cache.redis.address",
		Description: "Redis server address (e.g., redis:6379)",
	},
	{
		ConfigKey:   "cache.redis.password",
		Description: "Redis password",
	},
	{
		ConfigKey:    "cache.redis.db",
		Description:  "Redis database number",
		DefaultValue: "0",
	},

	// ==========================================================================
	// Telemetry Configuration
	// ==========================================================================
	{
		ConfigKey:    "server.telemetry.otel.enabled",
		Description:  "Enable OpenTelemetry telemetry",
		DefaultValue: "false",
	},
	{
		ConfigKey:   "server.telemetry.otel.collector_url",
		Description: "OTLP collector endpoint (e.g., http://otel-collector:4317)",
	},
	{
		ConfigKey:    "server.telemetry.otel.service_name",
		Description:  "Service name for telemetry",
		DefaultValue: "everstack-gateway",
	},

	// ==========================================================================
	// Feature Flags
	// ==========================================================================
	{
		ConfigKey:    "features.gateway.enable_streaming",
		Description:  "Enable streaming responses",
		DefaultValue: "true",
	},
	{
		ConfigKey:    "features.gateway.enable_response_caching",
		Description:  "Enable response caching",
		DefaultValue: "true",
	},
	{
		ConfigKey:    "features.gateway.enable_request_logging",
		Description:  "Enable request logging",
		DefaultValue: "true",
	},
	{
		ConfigKey:    "features.gateway.enable_cost_tracking",
		Description:  "Enable cost tracking for API calls",
		DefaultValue: "true",
	},
	{
		ConfigKey:    "features.gateway.enable_embeddings",
		Description:  "Enable embeddings endpoint",
		DefaultValue: "true",
	},
	{
		ConfigKey:    "features.gateway.enable_function_calling",
		Description:  "Enable function calling support",
		DefaultValue: "true",
	},
	{
		ConfigKey:    "features.fastpath.enabled",
		Description:  "Enable fast-path optimizations",
		DefaultValue: "true",
	},

	// ==========================================================================
	// TLS Configuration
	// ==========================================================================
	{
		ConfigKey:    "server.tls.enabled",
		Description:  "Enable TLS/HTTPS",
		DefaultValue: "false",
	},
	{
		ConfigKey:   "server.tls.cert_path",
		Description: "Path to TLS certificate file",
	},
	{
		ConfigKey:   "server.tls.key_path",
		Description: "Path to TLS private key file",
	},

	// ==========================================================================
	// Catalog Configuration
	// ==========================================================================
	{
		ConfigKey:    "server.catalog.source",
		Description:  "Catalog source: 'remote' or 'local'",
		DefaultValue: "remote",
	},
	{
		ConfigKey:   "server.catalog.remote_url",
		Description: "URL for remote model catalog",
	},
	{
		ConfigKey:   "server.catalog.local_path",
		Description: "Path to local model catalog directory",
	},
	{
		ConfigKey:    "server.catalog.enable_auto_sync",
		Description:  "Enable automatic catalog syncing",
		DefaultValue: "true",
	},

	// ==========================================================================
	// CORS Configuration
	// ==========================================================================
	{
		ConfigKey:    "server.cors.enabled",
		Description:  "Enable CORS",
		DefaultValue: "true",
	},

	// ==========================================================================
	// Metrics Configuration
	// ==========================================================================
	{
		ConfigKey:    "server.metrics.enabled",
		Description:  "Enable Prometheus metrics",
		DefaultValue: "true",
	},
	{
		ConfigKey:    "server.metrics.port",
		Description:  "Metrics server port",
		DefaultValue: "9090",
	},

	// ==========================================================================
	// Tracing Configuration
	// ==========================================================================
	{
		ConfigKey:    "server.tracing.enabled",
		Description:  "Enable distributed tracing",
		DefaultValue: "false",
	},
	{
		ConfigKey:   "server.tracing.otel.endpoint",
		Description: "OpenTelemetry tracing endpoint",
	},
	{
		ConfigKey:    "server.tracing.fraction",
		Description:  "Sampling fraction for traces (0.0 to 1.0)",
		DefaultValue: "0.1",
	},

	// ==========================================================================
	// Remote Config
	// ==========================================================================
	{
		ConfigKey:   "config_url",
		Description: "URL to fetch configuration from (supports http/https)",
	},
	{
		ConfigKey:   "config_auth_token",
		Description: "Bearer token for authenticated remote config fetching",
	},

	// ==========================================================================
	// Cloud Services (Everstack Platform)
	// ==========================================================================
	{},
	{
		ConfigKey:    "services.auth.url",
		Description:  "Auth service URL (future)",
		DefaultValue: "https://auth.everstack.ai",
	},
	{
		ConfigKey:    "services.functions.url",
		Description:  "Functions service URL (future)",
		DefaultValue: "https://functions.everstack.ai",
	},
	{
		ConfigKey:    "services.prompts.url",
		Description:  "Prompts service URL (future)",
		DefaultValue: "https://prompts.everstack.ai",
	},

	{},
	{},

	// ==========================================================================
	// Environment
	// ==========================================================================
	{
		ConfigKey:    "env",
		Description:  "Environment: 'development', 'staging', 'production'",
		DefaultValue: "production",
	},
}

// BindEnvVars binds all registered environment variables to a Viper instance.
// This must be called before Unmarshal to ensure env vars override config values.
func BindEnvVars(v *viper.Viper) {
	for _, ev := range EnvVarRegistry {
		_ = v.BindEnv(ev.ConfigKey, ev.EnvName)
	}
}

// GetEnvVarByConfigKey looks up an env var definition by its config key
func GetEnvVarByConfigKey(configKey string) *EnvVar {
	for i := range EnvVarRegistry {
		if EnvVarRegistry[i].ConfigKey == configKey {
			return &EnvVarRegistry[i]
		}
	}
	return nil
}

// GetEnvVarByName looks up an env var definition by its environment variable name
func GetEnvVarByName(envName string) *EnvVar {
	for i := range EnvVarRegistry {
		if EnvVarRegistry[i].EnvName == envName {
			return &EnvVarRegistry[i]
		}
	}
	return nil
}

// ListEnvVars returns all registered environment variables (useful for documentation)
func ListEnvVars() []EnvVar {
	result := make([]EnvVar, len(EnvVarRegistry))
	copy(result, EnvVarRegistry)
	return result
}
