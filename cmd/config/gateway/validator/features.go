package validator

// FeaturesConfig mirrors the `features` section of gateway.yaml for flagging
// optional capabilities at runtime.
type FeaturesConfig struct {
	Server  ServerFeaturesConfig  `mapstructure:"server"`
	Gateway GatewayFeaturesConfig `mapstructure:"gateway"`
}

// ServerFeaturesConfig captures server-level feature flags.
type ServerFeaturesConfig struct {
	EnableNewLoadBalancer   bool `mapstructure:"enable_new_load_balancer"`
	EnableExperimentalAPIV2 bool `mapstructure:"enable_experimental_api_v2"`
	EnableDebugEndpoints    bool `mapstructure:"enable_debug_endpoints"`
	EnableProfiling         bool `mapstructure:"enable_profiling"`
}

// GatewayFeaturesConfig captures gateway-level feature flags.
// We only map the ones we currently consume in code; more can be added later.
type GatewayFeaturesConfig struct {
	EnableFunctionCalling       bool `mapstructure:"enable_function_calling"`
	EnableEmbeddings            bool `mapstructure:"enable_embeddings"`
	EnableAgents                bool `mapstructure:"enable_agents"`
	EnableStreaming             bool `mapstructure:"enable_streaming"`
	EnableModelFineTuning       bool `mapstructure:"enable_model_fine_tuning"`
	EnableCustomModels          bool `mapstructure:"enable_custom_models"`
	EnableModelMetrics          bool `mapstructure:"enable_model_metrics"`
	EnableCostTracking          bool `mapstructure:"enable_cost_tracking"`
	EnableResponseCaching       bool `mapstructure:"enable_response_caching"`
	EnableRequestBatching       bool `mapstructure:"enable_request_batching"`
	EnableConnectionPooling     bool `mapstructure:"enable_connection_pooling"`
	EnableRequestLogging        bool `mapstructure:"enable_request_logging"`
	EnablePerformanceMonitoring bool `mapstructure:"enable_performance_monitoring"`
	EnableHealthChecks          bool `mapstructure:"enable_health_checks"`

	// Optional: whether to expose SSE formatting on top of streaming
	// This is intentionally duplicated here to keep all gateway feature
	// toggles under a single section in the YAML.
	EnableSSE bool `mapstructure:"enable_sse"`
}
