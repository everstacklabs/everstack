package attributes

import (
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// SetRequestMetadata sets basic request metadata attributes on a span
func SetRequestMetadata(span trace.Span, messageCount int, stream bool, sampling gw.SamplingParams) {
	attrs := []attribute.KeyValue{
		attribute.Int(RequestMessageCount, messageCount),
		attribute.Bool(RequestStream, stream),
		attribute.Float64(RequestTemperature, sampling.Temperature),
		attribute.Float64(RequestTopP, sampling.TopP),
		attribute.Int(RequestMaxTokens, sampling.MaxTokens),
	}

	if sampling.FrequencyPenalty != 0 {
		attrs = append(attrs, attribute.Float64(RequestFrequencyPenalty, sampling.FrequencyPenalty))
	}
	if sampling.PresencePenalty != 0 {
		attrs = append(attrs, attribute.Float64(RequestPresencePenalty, sampling.PresencePenalty))
	}
	if len(sampling.Stop) > 0 {
		attrs = append(attrs, attribute.String(RequestStop, SerializeToJSON(sampling.Stop)))
	}

	span.SetAttributes(attrs...)
}

// SetMessageStructure sets message structure metadata attributes on a span
func SetMessageStructure(span trace.Span, meta MessageMetadata) {
	attrs := []attribute.KeyValue{
		attribute.String(RequestMessageRoles, SerializeRoles(meta.Roles)),
		attribute.String(RequestMessageSizes, SerializeSizes(meta.Sizes)),
		attribute.Bool(RequestHasSystemPrompt, meta.HasSystemPrompt),
		attribute.Bool(RequestHasImages, meta.HasImages),
		attribute.Bool(RequestHasToolCalls, meta.HasToolCalls),
		attribute.String(RequestContentTypes, SerializeContentTypes(meta.ContentTypes)),
		attribute.Int(RequestTotalContentChars, meta.TotalChars),
	}

	if meta.SystemPromptLength > 0 {
		attrs = append(attrs, attribute.Int(LLMRequestSystemPromptLength, meta.SystemPromptLength))
	}
	if meta.UserMessageCount > 0 {
		attrs = append(attrs, attribute.Int(LLMRequestUserMessagesCount, meta.UserMessageCount))
	}
	if meta.AssistantMessageCount > 0 {
		attrs = append(attrs, attribute.Int(LLMRequestAssistantMessagesCount, meta.AssistantMessageCount))
	}

	span.SetAttributes(attrs...)
}

// SetBusinessContext sets business context attributes (user, tenant, API key) on a span
func SetBusinessContext(span trace.Span, userID, apiKeyHash, tenantID string) {
	attrs := []attribute.KeyValue{}

	if userID != "" {
		attrs = append(attrs, attribute.String(RequestUserID, userID))
	}
	if apiKeyHash != "" {
		attrs = append(attrs, attribute.String(RequestAPIKeyHash, apiKeyHash))
	}
	if tenantID != "" {
		attrs = append(attrs, attribute.String(RequestTenantID, tenantID))
	}

	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
}

// SetNormalizationMetadata sets normalization-specific metadata on a span
func SetNormalizationMetadata(span trace.Span, durationMs int64, configApplied bool) {
	span.SetAttributes(
		attribute.Int64(NormalizationDurationMs, durationMs),
		attribute.Bool(NormalizationConfigApplied, configApplied),
	)
}

// SetModelResolution sets model resolution metadata on a span
func SetModelResolution(span trace.Span, requested, provider, resolved, strategy string, durationMs int64, routerEnabled, fallbackAvailable bool) {
	attrs := []attribute.KeyValue{
		attribute.String(ModelRequested, requested),
		attribute.String(ModelResolved, resolved),
		attribute.String(ResolutionStrategy, strategy),
		attribute.Int64(ResolutionDurationMs, durationMs),
		attribute.Bool(ResolutionRouterEnabled, routerEnabled),
		attribute.Bool(ResolutionFallbackAvailable, fallbackAvailable),
	}

	if provider != "" {
		attrs = append(attrs, attribute.String(ModelProvider, provider))
	}

	span.SetAttributes(attrs...)
}

// SetHTTPRequest sets HTTP request metadata on a span
func SetHTTPRequest(span trace.Span, method, url string, bodySize int) {
	attrs := []attribute.KeyValue{
		attribute.String(HTTPMethod, method),
		attribute.String(HTTPURL, url),
	}

	if bodySize > 0 {
		attrs = append(attrs, attribute.Int(HTTPRequestBodySize, bodySize))
	}

	span.SetAttributes(attrs...)
}

// SetHTTPResponse sets HTTP response metadata on a span
func SetHTTPResponse(span trace.Span, statusCode, bodySize int, latencyMs int64) {
	attrs := []attribute.KeyValue{
		attribute.Int(HTTPStatusCode, statusCode),
		attribute.Int64(HTTPLatencyMs, latencyMs),
	}

	if bodySize > 0 {
		attrs = append(attrs, attribute.Int(HTTPResponseBodySize, bodySize))
	}

	span.SetAttributes(attrs...)
}

// SetRateLimitInfo sets rate limit information from headers on a span
func SetRateLimitInfo(span trace.Span, info *ratelimit.RateLimitInfo) {
	if info == nil {
		return
	}

	attrs := []attribute.KeyValue{}

	if info.RequestLimit > 0 {
		attrs = append(attrs, attribute.Int(RateLimitRequests, info.RequestLimit))
	}
	if info.TokenLimit > 0 {
		attrs = append(attrs, attribute.Int(RateLimitTokens, info.TokenLimit))
	}
	if info.RequestRemaining >= 0 {
		attrs = append(attrs, attribute.Int(RateLimitRemainingRequests, info.RequestRemaining))
	}
	if info.TokenRemaining >= 0 {
		attrs = append(attrs, attribute.Int(RateLimitRemainingTokens, info.TokenRemaining))
	}
	if info.RequestReset > 0 {
		attrs = append(attrs, attribute.Int(RateLimitResetRequests, info.RequestReset))
	}
	if info.TokenReset > 0 {
		attrs = append(attrs, attribute.Int(RateLimitResetTokens, info.TokenReset))
	}

	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
}

// SetLLMRequest sets LLM request metadata and payload on a span
func SetLLMRequest(span trace.Span, model string, meta MessageMetadata, sampling gw.SamplingParams) {
	attrs := []attribute.KeyValue{
		attribute.String(LLMRequestModel, model),
		attribute.Int(LLMRequestMessageCount, len(meta.Roles)),
		attribute.Int(LLMRequestTotalContentLength, meta.TotalChars),
	}

	if meta.SystemPromptLength > 0 {
		attrs = append(attrs, attribute.Int(LLMRequestSystemPromptLength, meta.SystemPromptLength))
	}
	if meta.UserMessageCount > 0 {
		attrs = append(attrs, attribute.Int(LLMRequestUserMessagesCount, meta.UserMessageCount))
	}
	if meta.AssistantMessageCount > 0 {
		attrs = append(attrs, attribute.Int(LLMRequestAssistantMessagesCount, meta.AssistantMessageCount))
	}

	// Add model parameters as JSON
	params := map[string]interface{}{
		"temperature": sampling.Temperature,
		"top_p":       sampling.TopP,
		"max_tokens":  sampling.MaxTokens,
		"stop":        sampling.Stop,
	}
	if paramsJSON := SerializeToJSON(params); paramsJSON != "" {
		attrs = append(attrs, attribute.String(LLMRequestModelParameters, paramsJSON))
	}

	span.SetAttributes(attrs...)
}

// SetLLMRequestPayload sets the full LLM request payload (messages) on a span with truncation
func SetLLMRequestPayload(span trace.Span, messages []gw.Message) {
	messagesJSON := SerializeAndTruncate(messages, SpanTypeProvider)
	if messagesJSON != "" {
		span.SetAttributes(attribute.String(LLMRequestMessages, messagesJSON))
	}
}

// SetLLMResponse sets LLM response metadata on a span
func SetLLMResponse(span trace.Span, model, responseID string, meta ResponseMetadata) {
	attrs := []attribute.KeyValue{
		attribute.String(LLMResponseModel, model),
		attribute.String(LLMResponseID, responseID),
		attribute.Int(LLMResponseChoiceCount, meta.ChoiceCount),
		attribute.Int(LLMResponseContentLength, meta.TotalContentLength),
	}

	if len(meta.FinishReasons) > 0 {
		if len(meta.FinishReasons) == 1 {
			attrs = append(attrs, attribute.String(LLMResponseFinishReason, meta.FinishReasons[0]))
		} else {
			attrs = append(attrs, attribute.String(LLMResponseFinishReason, SerializeFinishReasons(meta.FinishReasons)))
		}
	}

	span.SetAttributes(attrs...)
}

// SetLLMResponsePayload sets the full LLM response payload (choices) on a span with truncation
func SetLLMResponsePayload(span trace.Span, choices []gw.Choice) {
	choicesJSON := SerializeAndTruncate(choices, SpanTypeProvider)
	if choicesJSON != "" {
		span.SetAttributes(attribute.String(LLMResponseChoices, choicesJSON))
	}
}

// SetLLMTokens sets token usage attributes on a span
func SetLLMTokens(span trace.Span, inputTokens, outputTokens, totalTokens int64) {
	span.SetAttributes(
		attribute.Int64(LLMTokensInput, inputTokens),
		attribute.Int64(LLMTokensOutput, outputTokens),
		attribute.Int64(LLMTokensTotal, totalTokens),
	)
}

// SetLLMCost sets cost breakdown attributes on a span
func SetLLMCost(span trace.Span, inputCost, outputCost, totalCost float64) {
	span.SetAttributes(
		attribute.Float64(LLMCostInput, inputCost),
		attribute.Float64(LLMCostOutput, outputCost),
		attribute.Float64(LLMCostTotal, totalCost),
		attribute.String(LLMCostCurrency, "USD"),
	)

	// CRITICAL: Also set cost_details JSON for trace transformer compatibility
	// The trace transformer expects this JSON field to aggregate costs across spans
	costDetailsJSON := SerializeToJSON(map[string]float64{
		"input":  inputCost,
		"output": outputCost,
		"total":  totalCost,
	})
	if costDetailsJSON != "" {
		span.SetAttributes(attribute.String("llm.cost_details", costDetailsJSON))
	}
}

// SetLLMStreamMetrics sets streaming-specific metrics on a span
func SetLLMStreamMetrics(span trace.Span, chunkCount int, firstChunkLatencyMs, totalLatencyMs int64, totalContentLength int) {
	attrs := []attribute.KeyValue{
		attribute.Int(LLMStreamChunkCount, chunkCount),
		attribute.Int64(LLMStreamFirstChunkLatencyMs, firstChunkLatencyMs),
		attribute.Int64(LLMStreamTotalLatencyMs, totalLatencyMs),
	}

	if totalContentLength > 0 {
		attrs = append(attrs, attribute.Int(LLMStreamTotalContentLength, totalContentLength))
		if chunkCount > 0 {
			avgChunkSize := totalContentLength / chunkCount
			attrs = append(attrs, attribute.Int(LLMStreamAverageChunkSize, avgChunkSize))
		}
	}

	if firstChunkLatencyMs > 0 {
		attrs = append(attrs, attribute.Int64(LLMStreamTimeToFirstTokenMs, firstChunkLatencyMs))
	}

	span.SetAttributes(attrs...)
}

// SetResponseProcessing sets response processing metadata on a span
func SetResponseProcessing(span trace.Span, model, responseID string, meta ResponseMetadata, durationMs int64) {
	attrs := []attribute.KeyValue{
		attribute.String(ResponseModel, model),
		attribute.String(ResponseID, responseID),
		attribute.Int(ResponseChoiceCount, meta.ChoiceCount),
		attribute.Int(ResponseTotalContentLength, meta.TotalContentLength),
		attribute.Bool(ResponseHasMultipleChoices, meta.HasMultipleChoices),
		attribute.Int64(ResponseProcessingDurationMs, durationMs),
	}

	if len(meta.FinishReasons) > 1 {
		attrs = append(attrs, attribute.String(ResponseFinishReasons, SerializeFinishReasons(meta.FinishReasons)))
	}

	span.SetAttributes(attrs...)
}

// SetTraceInput sets the trace-level input payload on the root span
func SetTraceInput(span trace.Span, messages []gw.Message) {
	inputJSON := SerializeAndTruncate(messages, SpanTypeNormalization)
	if inputJSON != "" {
		span.SetAttributes(attribute.String(TraceInput, inputJSON))
	}
}

// SetTraceOutput sets the trace-level output payload on the root span
func SetTraceOutput(span trace.Span, choices []gw.Choice) {
	outputJSON := SerializeAndTruncate(choices, SpanTypeResponse)
	if outputJSON != "" {
		span.SetAttributes(attribute.String(TraceOutput, outputJSON))
	}
}

// SetProviderMetadata sets provider-specific metadata on a span
func SetProviderMetadata(span trace.Span, apiVersion, region, endpoint string) {
	attrs := []attribute.KeyValue{}

	if apiVersion != "" {
		attrs = append(attrs, attribute.String(ProviderAPIVersion, apiVersion))
	}
	if region != "" {
		attrs = append(attrs, attribute.String(ProviderRegion, region))
	}
	if endpoint != "" {
		attrs = append(attrs, attribute.String(ProviderEndpoint, endpoint))
	}

	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
}

// SetTimingBreakdown sets timing breakdown for different processing stages
func SetTimingBreakdown(span trace.Span, normalizationMs, resolutionMs, providerCallMs, responseProcessMs int64) {
	attrs := []attribute.KeyValue{}

	if normalizationMs > 0 {
		attrs = append(attrs, attribute.Int64(TimingNormalization, normalizationMs))
	}
	if resolutionMs > 0 {
		attrs = append(attrs, attribute.Int64(TimingModelResolution, resolutionMs))
	}
	if providerCallMs > 0 {
		attrs = append(attrs, attribute.Int64(TimingProviderCall, providerCallMs))
	}
	if responseProcessMs > 0 {
		attrs = append(attrs, attribute.Int64(TimingResponseProcess, responseProcessMs))
	}

	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
}

// SetTokenEfficiency sets token efficiency metrics on a span
func SetTokenEfficiency(span trace.Span, totalTokens int64, latencyMs int64, totalCost float64) {
	if latencyMs <= 0 || totalTokens <= 0 {
		return
	}

	// Calculate tokens per second
	latencySec := float64(latencyMs) / 1000.0
	tokensPerSec := float64(totalTokens) / latencySec

	attrs := []attribute.KeyValue{
		attribute.Float64(TokensPerSecond, tokensPerSec),
	}

	// Calculate cost per token if cost is available
	if totalCost > 0 {
		costPerToken := totalCost / float64(totalTokens)
		attrs = append(attrs, attribute.Float64(CostPerToken, costPerToken))
	}

	span.SetAttributes(attrs...)
}

// SetEnhancedStreamMetrics sets enhanced streaming metrics including inter-chunk latency and chunk size distribution
func SetEnhancedStreamMetrics(span trace.Span, chunkSizes []int, chunkLatencies []int64) {
	if len(chunkSizes) == 0 {
		return
	}

	attrs := []attribute.KeyValue{}

	// Serialize chunk sizes
	chunkSizesJSON := SerializeToJSON(chunkSizes)
	if chunkSizesJSON != "" {
		attrs = append(attrs, attribute.String(StreamChunkSizes, chunkSizesJSON))
	}

	// Calculate min/max chunk sizes
	minSize, maxSize := chunkSizes[0], chunkSizes[0]
	for _, size := range chunkSizes {
		if size < minSize {
			minSize = size
		}
		if size > maxSize {
			maxSize = size
		}
	}
	attrs = append(attrs,
		attribute.Int(StreamMinChunkSize, minSize),
		attribute.Int(StreamMaxChunkSize, maxSize),
	)

	// Calculate average inter-chunk latency if available
	if len(chunkLatencies) > 1 {
		var totalInterChunkLatency int64
		for i := 1; i < len(chunkLatencies); i++ {
			totalInterChunkLatency += chunkLatencies[i] - chunkLatencies[i-1]
		}
		avgInterChunkLatency := totalInterChunkLatency / int64(len(chunkLatencies)-1)
		attrs = append(attrs, attribute.Int64(StreamInterChunkLatencyMs, avgInterChunkLatency))
	}

	if len(attrs) > 0 {
		span.SetAttributes(attrs...)
	}
}

// SetErrorDetails sets structured error information on a span
func SetErrorDetails(span trace.Span, errorType string, retryable bool, provider string) {
	attrs := []attribute.KeyValue{
		attribute.Bool(ErrorRetryable, retryable),
	}

	if errorType != "" {
		attrs = append(attrs, attribute.String(ErrorType, errorType))
	}
	if provider != "" {
		attrs = append(attrs, attribute.String(ErrorProvider, provider))
	}

	span.SetAttributes(attrs...)
}

// SetCacheMetadata sets cache-related metadata on a span
func SetCacheMetadata(span trace.Span, cacheHit bool, cacheKey string) {
	attrs := []attribute.KeyValue{
		attribute.Bool(CacheHit, cacheHit),
	}

	if cacheKey != "" {
		attrs = append(attrs, attribute.String(CacheKey, cacheKey))
	}

	span.SetAttributes(attrs...)
}
