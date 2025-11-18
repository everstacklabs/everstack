package attributes

// Attribute name constants - single source of truth for all span attributes
// This prevents typos and provides IDE autocomplete for attribute names

const (
	// Request attributes - basic request metadata
	RequestStream       = "request.stream"
	RequestMessageCount = "request.message_count"
	RequestModel        = "request.model"
	RequestUserID       = "request.user_id"
	RequestAPIKeyHash   = "request.api_key_hash"
	RequestTenantID     = "request.tenant_id"

	// Request message structure attributes
	RequestMessageRoles      = "request.message_roles"       // JSON array of role strings
	RequestMessageSizes      = "request.message_sizes"       // JSON array of message sizes in bytes
	RequestHasSystemPrompt   = "request.has_system_prompt"   // bool
	RequestHasImages         = "request.has_images"          // bool
	RequestHasToolCalls      = "request.has_tool_calls"      // bool
	RequestContentTypes      = "request.content_types"       // JSON array of content type arrays per message
	RequestTotalContentChars = "request.total_content_chars" // Total character count across all messages

	// Request sampling parameters
	RequestTemperature      = "request.temperature"
	RequestTopP             = "request.top_p"
	RequestMaxTokens        = "request.max_tokens"
	RequestStop             = "request.stop" // JSON array
	RequestFrequencyPenalty = "request.frequency_penalty"
	RequestPresencePenalty  = "request.presence_penalty"

	// Normalization metadata
	NormalizationDurationMs    = "normalization.duration_ms"
	NormalizationConfigApplied = "normalization.config_applied" // bool - whether config overrides were applied

	// Model resolution attributes
	ModelRequested              = "model.requested"
	ModelProvider               = "model.provider"
	ModelResolved               = "model.resolved"
	ResolutionStrategy          = "resolution.strategy" // "direct", "alias", "fallback"
	ResolutionDurationMs        = "resolution.duration_ms"
	ResolutionRouterEnabled     = "resolution.router_enabled"     // bool
	ResolutionFallbackAvailable = "resolution.fallback_available" // bool

	// HTTP request attributes
	HTTPMethod             = "http.method"
	HTTPURL                = "http.url"
	HTTPRequestBodySize    = "http.request.body_size"
	HTTPRequestContentType = "http.request.content_type"

	// HTTP response attributes
	HTTPStatusCode          = "http.status_code"
	HTTPResponseBodySize    = "http.response.body_size"
	HTTPResponseContentType = "http.response.content_type"
	HTTPLatencyMs           = "http.latency_ms"

	// Rate limit attributes
	RateLimitRequests          = "ratelimit.limit_requests"
	RateLimitTokens            = "ratelimit.limit_tokens"
	RateLimitRemainingRequests = "ratelimit.remaining_requests"
	RateLimitRemainingTokens   = "ratelimit.remaining_tokens"
	RateLimitResetRequests     = "ratelimit.reset_requests"
	RateLimitResetTokens       = "ratelimit.reset_tokens"

	// LLM request attributes
	LLMOperation                     = "llm.operation" // e.g., "chat", "embeddings"
	LLMRequestModel                  = "llm.request.model"
	LLMRequestMessageCount           = "llm.request.message_count"
	LLMRequestStream                 = "llm.request.stream"
	LLMRequestMessages               = "llm.request.messages"             // JSON payload (truncated)
	LLMRequestModelParameters        = "llm.request.model_parameters"     // JSON parameters
	LLMRequestSystemPromptLength     = "llm.request.system_prompt_length" // chars
	LLMRequestUserMessagesCount      = "llm.request.user_messages_count"
	LLMRequestAssistantMessagesCount = "llm.request.assistant_messages_count"
	LLMRequestTotalContentLength     = "llm.request.total_content_length" // chars

	// LLM response attributes
	LLMResponseModel         = "llm.response.model"
	LLMResponseID            = "llm.response.id"
	LLMResponseChoices       = "llm.response.choices" // JSON payload (truncated)
	LLMResponseChoiceCount   = "llm.response.choice_count"
	LLMResponseContentLength = "llm.response.content_length" // chars of generated text
	LLMResponseFinishReason  = "llm.response.finish_reason"
	LLMResponseCreatedAt     = "llm.response.created_at"

	// LLM token usage attributes
	LLMTokensInput  = "llm.tokens.input"
	LLMTokensOutput = "llm.tokens.output"
	LLMTokensTotal  = "llm.tokens.total"

	// LLM cost attributes
	LLMCostInput    = "llm.cost.input"    // USD
	LLMCostOutput   = "llm.cost.output"   // USD
	LLMCostTotal    = "llm.cost.total"    // USD
	LLMCostCurrency = "llm.cost.currency" // "USD"

	// LLM streaming attributes
	LLMStreamChunkIndex          = "llm.stream.chunk_index" // Index of individual chunk
	LLMStreamChunkCount          = "llm.stream.chunk_count"
	LLMStreamFirstChunkLatencyMs = "llm.stream.first_chunk_latency_ms"
	LLMStreamTotalLatencyMs      = "llm.stream.total_latency_ms"
	LLMStreamTotalContentLength  = "llm.stream.total_content_length" // accumulated chars
	LLMStreamAverageChunkSize    = "llm.stream.average_chunk_size"   // chars
	LLMStreamTimeToFirstTokenMs  = "llm.stream.time_to_first_token_ms"

	// Response processing attributes
	ResponseModel                = "response.model"
	ResponseID                   = "response.id"
	ResponseChoiceCount          = "response.choice_count"
	ResponseProcessingDurationMs = "response.processing_duration_ms"
	ResponseTotalContentLength   = "response.total_content_length" // chars across all choices
	ResponseHasMultipleChoices   = "response.has_multiple_choices" // bool
	ResponseFinishReasons        = "response.finish_reasons"       // JSON array if multiple choices
	ResponsePromptTokens         = "response.prompt_tokens"
	ResponseCompletionTokens     = "response.completion_tokens"
	ResponseTotalTokens          = "response.total_tokens"

	// General span attributes
	LatencyMs  = "latency_ms"
	Provider   = "provider"
	TenantID   = "tenant.id"    // Tenant identifier (general use)
	UserID     = "user_id"      // User identifier (general use)
	APIKeyHash = "api_key_hash" // Hashed API key for security

	// Trace-level attributes (set on root span)
	TraceInput     = "trace.input"      // JSON payload of input
	TraceOutput    = "trace.output"     // JSON payload of output
	TraceSessionID = "trace.session_id" // Session identifier
	TraceUserID    = "trace.user_id"    // User identifier (trace level)
	TraceName      = "trace.name"       // Trace name/description
	TraceTags      = "trace.tags"       // JSON array of tags
	TraceMetadata  = "trace.metadata"   // JSON object of metadata

	// Correlation and linking
	CorrelationID = "correlation_id" // Request correlation ID for log-to-trace linking

	// Fallback attributes
	FallbackAttempt   = "fallback.attempt"   // Fallback attempt number
	FallbackReason    = "fallback.reason"    // Reason for fallback
	FallbackTriggered = "fallback.triggered" // Whether fallback was triggered (bool)

	// Observation metadata (Langfuse/Portkey compatibility)
	ObservationType  = "observation.type"  // Type: SPAN, GENERATION, EVENT, CHAIN, TOOL
	ObservationLevel = "observation.level" // Level: DEFAULT, DEBUG, ERROR

	// Workflow/execution metadata
	StepNumber = "step.number" // Execution step number for ordering
	NodeName   = "node.name"   // Workflow node name

	// Provider-specific metadata (enhanced observability)
	ProviderAPIVersion = "provider.api_version" // Provider API version
	ProviderRegion     = "provider.region"      // Provider region/datacenter
	ProviderEndpoint   = "provider.endpoint"    // Provider endpoint URL

	// Timing breakdowns (enhanced observability)
	TimingNormalization   = "timing.normalization_ms"    // Time spent normalizing request
	TimingModelResolution = "timing.model_resolution_ms" // Time spent resolving model
	TimingProviderCall    = "timing.provider_call_ms"    // Time spent in provider API call
	TimingResponseProcess = "timing.response_process_ms" // Time spent processing response

	// Token efficiency metrics (enhanced observability)
	TokensPerSecond = "llm.tokens_per_second" // Throughput in tokens/second
	CostPerToken    = "llm.cost_per_token"    // Cost efficiency in USD per token

	// Streaming enhancements (enhanced observability)
	StreamInterChunkLatencyMs = "llm.stream.inter_chunk_latency_ms" // Average time between chunks
	StreamChunkSizes          = "llm.stream.chunk_sizes"            // JSON array of chunk sizes
	StreamMinChunkSize        = "llm.stream.min_chunk_size"         // Minimum chunk size in chars
	StreamMaxChunkSize        = "llm.stream.max_chunk_size"         // Maximum chunk size in chars

	// Error details (enhanced observability)
	ErrorType      = "error.type"      // Error type/category
	ErrorRetryable = "error.retryable" // Whether error is retryable (bool)
	ErrorProvider  = "error.provider"  // Provider that generated the error

	// Cache/optimization hints (enhanced observability)
	CacheHit = "cache.hit" // Whether request was served from cache (bool)
	CacheKey = "cache.key" // Cache key used
)
