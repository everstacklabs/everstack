package telemetry

import (
	"context"
	"fmt"

	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// addCorrelationIDToSpan extracts correlation_id from context and adds it to the span
// if present. This enables log-to-trace linking via correlation_id.
func addCorrelationIDToSpan(ctx context.Context, span trace.Span) {
	if correlationID := correlation.GetCorrelationID(ctx); correlationID != "" {
		span.SetAttributes(attribute.String("correlation_id", correlationID))
	}
}

// StartGatewaySpan starts a new trace span for gateway operations
// Follows Portkey/Bifrost pattern for LLM gateway tracing
// Automatically adds observation type and applies trace context
func StartGatewaySpan(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	// Add observation type based on span name
	obsType := DetermineObservationTypeFromSpanName(name)
	allOpts := []trace.SpanStartOption{
		WithObservationType(obsType),
		WithObservationLevel(ObservationLevelDefault),
	}
	allOpts = append(allOpts, opts...)

	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, name, allOpts...)

	// Apply trace context if available
	traceCtx := GetTraceContext(ctx)
	traceCtx.ApplyToSpan(span)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// StartProviderSpan starts a child span for provider API calls
// Creates CLIENT span kind to represent outbound HTTP requests
// Provider spans are marked as GENERATION type for Langfuse compatibility
func StartProviderSpan(ctx context.Context, provider, model string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	spanName := fmt.Sprintf("provider.%s.chat", provider)

	// Prepend span kind, observation type, and base attributes
	allOpts := []trace.SpanStartOption{
		trace.WithSpanKind(trace.SpanKindClient),
		WithObservationType(ObservationTypeGeneration), // Provider calls are generations
		WithObservationLevel(ObservationLevelDefault),
		trace.WithAttributes(
			attribute.String("llm.provider", provider),
			attribute.String("llm.model", model),
		),
	}
	allOpts = append(allOpts, opts...)

	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, spanName, allOpts...)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// StartEmbeddingSpan starts a span for embedding operations
func StartEmbeddingSpan(ctx context.Context, model string, inputCount int, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	allOpts := []trace.SpanStartOption{
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("llm.operation", "embeddings"),
			attribute.String("llm.model", model),
			attribute.Int("llm.embeddings.input_count", inputCount),
		),
	}
	allOpts = append(allOpts, opts...)

	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, "gateway.embeddings", allOpts...)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// StartStreamChunkSpan starts a span for individual streaming chunks
// Only used when TraceStreamChunks is enabled (detailed mode)
// Stream chunks are marked as EVENT type
func StartStreamChunkSpan(ctx context.Context, chunkIndex int) (context.Context, trace.Span) {
	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, "stream.chunk",
		trace.WithSpanKind(trace.SpanKindInternal),
		WithObservationType(ObservationTypeEvent),
		WithObservationLevel(ObservationLevelDebug),
		trace.WithAttributes(
			attribute.Int("llm.stream.chunk_index", chunkIndex),
		),
	)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// StartFallbackSpan starts a child span for fallback attempts
// Replaces span events with proper hierarchical spans
func StartFallbackSpan(ctx context.Context, attempt int, reason string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	spanName := fmt.Sprintf("fallback.attempt.%d", attempt)

	allOpts := []trace.SpanStartOption{
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.Int("fallback.attempt", attempt),
			attribute.String("fallback.reason", reason),
		),
	}
	allOpts = append(allOpts, opts...)

	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, spanName, allOpts...)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// StartKeyRotationSpan starts a span for key rotation attempts
func StartKeyRotationSpan(ctx context.Context, provider string) (context.Context, trace.Span) {
	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, "key.rotation",
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("llm.provider", provider),
		),
	)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// StartModelResolutionSpan starts a span for model routing/resolution
func StartModelResolutionSpan(ctx context.Context, requestedModel string) (context.Context, trace.Span) {
	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, "gateway.model.resolution",
		trace.WithSpanKind(trace.SpanKindInternal),
		WithObservationType(ObservationTypeSpan),
		WithObservationLevel(ObservationLevelDefault),
		trace.WithAttributes(
			attribute.String("model.requested", requestedModel),
		),
	)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// StartRequestNormalizationSpan starts a span for request normalization and validation
func StartRequestNormalizationSpan(ctx context.Context) (context.Context, trace.Span) {
	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, "gateway.request.normalize",
		trace.WithSpanKind(trace.SpanKindInternal),
		WithObservationType(ObservationTypeSpan),
		WithObservationLevel(ObservationLevelDefault),
	)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// StartResponseProcessingSpan starts a span for response processing
func StartResponseProcessingSpan(ctx context.Context) (context.Context, trace.Span) {
	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	ctx, span := tracer.Start(ctx, "gateway.response.process",
		trace.WithSpanKind(trace.SpanKindInternal),
		WithObservationType(ObservationTypeSpan),
		WithObservationLevel(ObservationLevelDefault),
	)

	// Add correlation_id to span for log-to-trace linking
	addCorrelationIDToSpan(ctx, span)

	return ctx, span
}

// Convenience wrappers for common attributes

// WithModel adds model attribute to span
func WithModel(model string) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String("model", model))
}

// WithProvider adds provider attribute to span
func WithProvider(provider string) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String("provider", provider))
}

// WithTenantID adds tenant.id attribute to span
func WithTenantID(tenantID string) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String("tenant.id", tenantID))
}

// WithRequestID adds request ID attribute to span
func WithRequestID(requestID string) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String("request.id", requestID))
}

// WithSpanKind sets the span kind
func WithSpanKind(kind trace.SpanKind) trace.SpanStartOption {
	return trace.WithSpanKind(kind)
}

// WithHTTPAttributes adds HTTP-specific attributes to a span
func WithHTTPAttributes(method, url string, statusCode int) trace.SpanStartOption {
	return trace.WithAttributes(
		attribute.String("http.method", method),
		attribute.String("http.url", url),
		attribute.Int("http.status_code", statusCode),
	)
}

// RecordLLMMetrics records LLM-specific metrics on a span
// Captures token usage, cost, and latency for LLM requests
func RecordLLMMetrics(span trace.Span, inputTokens, outputTokens int64, cost float64, latencyMs int64) {
	span.SetAttributes(
		attribute.Int64("llm.tokens.input", inputTokens),
		attribute.Int64("llm.tokens.output", outputTokens),
		attribute.Int64("llm.tokens.total", inputTokens+outputTokens),
		attribute.Float64("llm.cost", cost),
		attribute.Int64("latency_ms", latencyMs),
	)
}

// RecordLLMMetricsWithCost records LLM metrics with detailed cost breakdown
func RecordLLMMetricsWithCost(span trace.Span, inputTokens, outputTokens int64, inputCost, outputCost, totalCost float64, latencyMs int64) {
	span.SetAttributes(
		attribute.Int64("llm.tokens.input", inputTokens),
		attribute.Int64("llm.tokens.output", outputTokens),
		attribute.Int64("llm.tokens.total", inputTokens+outputTokens),
		attribute.Float64("llm.cost.input", inputCost),
		attribute.Float64("llm.cost.output", outputCost),
		attribute.Float64("llm.cost.total", totalCost),
		attribute.Float64("llm.cost", totalCost), // Backward compatibility
		attribute.Int64("latency_ms", latencyMs),
	)

	// Add usage and cost details as JSON for Langfuse compatibility
	usageDetailsJSON := SerializeToJSON(map[string]int64{
		"input":  inputTokens,
		"output": outputTokens,
		"total":  inputTokens + outputTokens,
	})
	if usageDetailsJSON != "" {
		span.SetAttributes(attribute.String("llm.usage_details", usageDetailsJSON))
	}

	costDetailsJSON := SerializeToJSON(map[string]float64{
		"input":  inputCost,
		"output": outputCost,
		"total":  totalCost,
	})
	if costDetailsJSON != "" {
		span.SetAttributes(attribute.String("llm.cost_details", costDetailsJSON))
	}
}

// RecordStreamingMetrics records streaming-specific metrics on a span
func RecordStreamingMetrics(span trace.Span, chunkCount int, firstChunkLatencyMs, totalLatencyMs int64) {
	span.SetAttributes(
		attribute.Int("llm.stream.chunk_count", chunkCount),
		attribute.Int64("llm.stream.first_chunk_latency_ms", firstChunkLatencyMs),
		attribute.Int64("llm.stream.total_latency_ms", totalLatencyMs),
	)
}

// RecordError records an error on a span with proper status
func RecordError(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetAttributes(attribute.Bool("error", true))
		span.SetStatus(codes.Error, err.Error())
	}
}

// AddFallbackEvent adds a fallback attempt event to a span
// Deprecated: Use StartFallbackSpan for hierarchical tracing
func AddFallbackEvent(span trace.Span, attempt int, provider string, reason string) {
	span.AddEvent("fallback.attempt", trace.WithAttributes(
		attribute.Int("attempt", attempt),
		attribute.String("provider", provider),
		attribute.String("reason", reason),
	))
}
