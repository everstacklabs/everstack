// Re-export types from proto for type safety
// The proto types use camelCase which is the canonical form
export type {
    RateLimitConfigJson as RateLimitConfig,
    LoadBalancerConfigJson as LoadBalancerConfig,
    FeaturesConfigJson as FeaturesConfig,
    CacheConfigJson as CacheConfig,
    TelemetryConfigJson as TelemetryConfig,
    CORSConfigJson as CORSConfig,
    RuntimeConfigJson as RuntimeConfig,
} from '@everstack/proto/everstack/config/v1/config_service_pb'

export type ViewMode = 'form' | 'yaml'

// ============================================================================
// UI Metadata for Config Forms
// These provide labels and descriptions for rendering forms
// The keys MUST match the proto field names for type safety
// ============================================================================

export interface FieldMetadata {
    label: string
    description: string
}

// Features config field metadata - keys match FeaturesConfigJson
export const FEATURES_FIELD_METADATA: Record<string, FieldMetadata> = {
    enableStreaming: {
        label: 'Streaming',
        description: 'Enable streaming responses from LLM providers',
    },
    enableEmbeddings: {
        label: 'Embeddings',
        description: 'Enable text embedding endpoints',
    },
    enableFunctionCalling: {
        label: 'Function Calling',
        description: 'Enable function/tool calling capabilities',
    },
    enableResponseCaching: {
        label: 'Response Caching',
        description: 'Cache responses to reduce API costs',
    },
    enableSse: {
        label: 'Server-Sent Events (SSE)',
        description: 'Enable SSE format for streaming responses',
    },
    enableRequestLogging: {
        label: 'Request Logging',
        description: 'Log all incoming requests',
    },
    enableHealthChecks: {
        label: 'Health Checks',
        description: 'Enable health check endpoints',
    },
    enableAgents: {
        label: 'Agents',
        description: 'Enable AI agent capabilities',
    },
} as const

// Telemetry trace options metadata
export const TELEMETRY_TRACE_METADATA: Record<string, FieldMetadata> = {
    traceProviderCalls: {
        label: 'Provider Calls',
        description: 'Trace individual provider API calls',
    },
    traceStreamChunks: {
        label: 'Stream Chunks',
        description: 'Trace individual streaming chunks',
    },
    traceFallbacks: {
        label: 'Fallbacks',
        description: 'Trace fallback behavior',
    },
} as const

// Rate limit key source options
export const RATE_LIMIT_KEY_SOURCES = [
    { value: 'correlation', label: 'Correlation ID' },
    { value: 'ip', label: 'IP Address' },
    { value: 'api_key', label: 'API Key' },
] as const

// Load balancer strategy options
export const LOAD_BALANCER_STRATEGIES = [
    { value: 'round_robin', label: 'Round Robin' },
    { value: 'weighted', label: 'Weighted' },
    { value: 'least_connections', label: 'Least Connections' },
] as const

// Cache type options
export const CACHE_TYPES = [
    { value: 'memory', label: 'Memory' },
    { value: 'redis', label: 'Redis' },
] as const

// Telemetry granularity options
export const TELEMETRY_GRANULARITIES = [
    { value: 'minimal', label: 'Minimal' },
    { value: 'standard', label: 'Standard' },
    { value: 'detailed', label: 'Detailed' },
] as const
