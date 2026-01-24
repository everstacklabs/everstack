import type { JSONSchema7 } from 'json-schema'

// ============================================================================
// JSON Schemas for Runtime Config Sections
// These schemas provide intellisense, validation, and documentation
// Field names match the proto-generated camelCase format
// ============================================================================

export const rateLimitSchema: JSONSchema7 = {
    $schema: 'http://json-schema.org/draft-07/schema#',
    title: 'Rate Limit Configuration',
    description: 'Configure rate limiting for the gateway',
    type: 'object',
    properties: {
        enabled: {
            type: 'boolean',
            description: 'Enable or disable rate limiting',
            default: false,
        },
        requestsPerMinute: {
            type: 'integer',
            description: 'Maximum number of requests allowed per minute',
            minimum: 1,
            default: 1000,
        },
        burst: {
            type: 'integer',
            description: 'Maximum burst size allowed above the rate limit',
            minimum: 1,
            default: 100,
        },
        keySource: {
            type: 'string',
            description: 'How to identify unique clients for rate limiting. Options: correlation (use correlation ID from request header), ip (use client IP address), api_key (use API key from request)',
            enum: ['correlation', 'ip', 'api_key'],
            default: 'correlation',
        },
    },
    additionalProperties: false,
}

export const loadBalancerSchema: JSONSchema7 = {
    $schema: 'http://json-schema.org/draft-07/schema#',
    title: 'Load Balancer Configuration',
    description: 'Configure load balancing across providers',
    type: 'object',
    properties: {
        enabled: {
            type: 'boolean',
            description: 'Enable or disable load balancing',
            default: false,
        },
        strategy: {
            type: 'string',
            description: 'Load balancing strategy. Options: round_robin (distribute evenly), weighted (distribute by weights), least_connections (route to least busy)',
            enum: ['round_robin', 'weighted', 'least_connections'],
            default: 'round_robin',
        },
        keySource: {
            type: 'string',
            description: 'How to maintain session affinity. Options: correlation, ip, api_key',
            enum: ['correlation', 'ip', 'api_key'],
            default: 'correlation',
        },
    },
    additionalProperties: false,
}

export const featuresSchema: JSONSchema7 = {
    $schema: 'http://json-schema.org/draft-07/schema#',
    title: 'Features Configuration',
    description: 'Enable or disable gateway features',
    type: 'object',
    properties: {
        enableStreaming: {
            type: 'boolean',
            description: 'Enable streaming responses from LLM providers',
            default: true,
        },
        enableEmbeddings: {
            type: 'boolean',
            description: 'Enable text embedding endpoints',
            default: true,
        },
        enableFunctionCalling: {
            type: 'boolean',
            description: 'Enable function/tool calling capabilities',
            default: true,
        },
        enableResponseCaching: {
            type: 'boolean',
            description: 'Cache responses to reduce API costs',
            default: false,
        },
        enableSse: {
            type: 'boolean',
            description: 'Enable Server-Sent Events (SSE) format for streaming responses',
            default: true,
        },
        enableRequestLogging: {
            type: 'boolean',
            description: 'Log all incoming requests',
            default: true,
        },
        enableHealthChecks: {
            type: 'boolean',
            description: 'Enable health check endpoints',
            default: true,
        },
        enableAgents: {
            type: 'boolean',
            description: 'Enable AI agent capabilities',
            default: false,
        },
    },
    additionalProperties: false,
}

export const cacheSchema: JSONSchema7 = {
    $schema: 'http://json-schema.org/draft-07/schema#',
    title: 'Cache Configuration',
    description: 'Configure response caching',
    type: 'object',
    properties: {
        enabled: {
            type: 'boolean',
            description: 'Enable or disable caching',
            default: false,
        },
        type: {
            type: 'string',
            description: 'Cache storage type. Options: memory (fast, lost on restart), redis (persistent, distributed)',
            enum: ['memory', 'redis'],
            default: 'memory',
        },
        ttl: {
            type: 'string',
            description: 'Cache time-to-live duration (e.g., "10m", "1h", "24h")',
            pattern: '^[0-9]+(s|m|h|d)$',
            default: '10m',
        },
        memoryMaxSize: {
            type: 'integer',
            description: 'Maximum number of items to cache in memory (memory type only)',
            minimum: 1000,
            default: 50000,
        },
        redisAddress: {
            type: 'string',
            description: 'Redis server address (redis type only)',
            default: 'localhost:6379',
        },
        redisDb: {
            type: 'integer',
            description: 'Redis database number (0-15)',
            minimum: 0,
            maximum: 15,
            default: 0,
        },
        redisPoolSize: {
            type: 'integer',
            description: 'Redis connection pool size',
            minimum: 1,
            default: 100,
        },
    },
    additionalProperties: false,
}

export const telemetrySchema: JSONSchema7 = {
    $schema: 'http://json-schema.org/draft-07/schema#',
    title: 'Telemetry Configuration',
    description: 'Configure OpenTelemetry tracing and metrics',
    type: 'object',
    properties: {
        enabled: {
            type: 'boolean',
            description: 'Enable or disable telemetry',
            default: false,
        },
        samplingRate: {
            type: 'number',
            description: 'Percentage of requests to trace (0.0 to 1.0, where 1.0 = 100%)',
            minimum: 0,
            maximum: 1,
            default: 0.1,
        },
        granularity: {
            type: 'string',
            description: 'Level of detail in traces. Options: minimal (basic logging), standard (timing and provider info), detailed (full trace)',
            enum: ['minimal', 'standard', 'detailed'],
            default: 'standard',
        },
        traceProviderCalls: {
            type: 'boolean',
            description: 'Trace individual provider API calls',
            default: true,
        },
        traceStreamChunks: {
            type: 'boolean',
            description: 'Trace individual streaming chunks',
            default: false,
        },
        traceFallbacks: {
            type: 'boolean',
            description: 'Trace fallback behavior',
            default: true,
        },
        collectorUrl: {
            type: 'string',
            description: 'OpenTelemetry collector URL',
            default: 'localhost:4317',
        },
        serviceName: {
            type: 'string',
            description: 'Service name for traces',
            default: 'everstack-gateway',
        },
    },
    additionalProperties: false,
}

export const corsSchema: JSONSchema7 = {
    $schema: 'http://json-schema.org/draft-07/schema#',
    title: 'CORS Configuration',
    description: 'Configure Cross-Origin Resource Sharing',
    type: 'object',
    properties: {
        enabled: {
            type: 'boolean',
            description: 'Enable or disable CORS',
            default: true,
        },
        allowedOrigins: {
            type: 'array',
            description: 'List of allowed origins (use "*" for all)',
            items: { type: 'string' },
            default: ['*'],
        },
        allowedMethods: {
            type: 'array',
            description: 'List of allowed HTTP methods',
            items: {
                type: 'string',
                enum: ['GET', 'POST', 'PUT', 'DELETE', 'PATCH', 'OPTIONS', 'HEAD'],
            },
            default: ['GET', 'POST', 'PUT', 'DELETE', 'OPTIONS'],
        },
        allowedHeaders: {
            type: 'array',
            description: 'List of allowed headers (use "*" for all)',
            items: { type: 'string' },
            default: ['*'],
        },
        exposedHeaders: {
            type: 'array',
            description: 'Headers that can be accessed by the client',
            items: { type: 'string' },
            default: [],
        },
        allowCredentials: {
            type: 'boolean',
            description: 'Allow cookies and authorization headers',
            default: false,
        },
        maxAge: {
            type: 'string',
            description: 'How long to cache preflight responses (in seconds)',
            default: '3600',
        },
    },
    additionalProperties: false,
}

// Map section names to their schemas
export const CONFIG_SCHEMAS: Record<string, JSONSchema7> = {
    rate_limit: rateLimitSchema,
    load_balancer: loadBalancerSchema,
    features: featuresSchema,
    cache: cacheSchema,
    telemetry: telemetrySchema,
    cors: corsSchema,
}
