package telemetry

import (
	"context"
	"fmt"

	"github.com/everstacklabs/everstack/internal/lib/correlation"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// addCorrelationIDToSpan extracts correlation_id from context and adds it to the span
// if present. This enables log-to-trace linking via correlation_id.
func addCorrelationIDToSpan(ctx context.Context, span trace.Span) {
	if correlationID := correlation.GetCorrelationID(ctx); correlationID != "" {
		span.SetAttributes(attribute.String(attrs.CorrelationID, correlationID))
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
			attribute.String(attrs.Provider, provider),
			attribute.String(attrs.LLMRequestModel, model),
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
			attribute.String(attrs.LLMOperation, "embeddings"),
			attribute.String(attrs.LLMRequestModel, model),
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
			attribute.Int(attrs.LLMStreamChunkIndex, chunkIndex),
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
			attribute.Int(attrs.FallbackAttempt, attempt),
			attribute.String(attrs.FallbackReason, reason),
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
			attribute.String(attrs.Provider, provider),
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
			attribute.String(attrs.ModelRequested, requestedModel),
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
	return trace.WithAttributes(attribute.String(attrs.LLMRequestModel, model))
}

// WithProvider adds provider attribute to span
func WithProvider(provider string) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String(attrs.Provider, provider))
}

// WithTenantID adds tenant.id attribute to span
func WithTenantID(tenantID string) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String(attrs.TenantID, tenantID))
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
// Deprecated: Use attrs.SetHTTPRequest() / attrs.SetHTTPResponse() from internal/telemetry/attributes instead
// For new code, prefer using InstrumentedTransport which automatically captures HTTP attributes
func WithHTTPAttributes(method, url string, statusCode int) trace.SpanStartOption {
	return trace.WithAttributes(
		attribute.String(attrs.HTTPMethod, method),
		attribute.String(attrs.HTTPURL, url),
		attribute.Int(attrs.HTTPStatusCode, statusCode),
	)
}

// RecordLLMMetrics records LLM-specific metrics on a span
// Deprecated: Use attrs.SetLLMTokens() from internal/telemetry/attributes instead
// This function is kept for backward compatibility and delegates to the new implementation
func RecordLLMMetrics(span trace.Span, inputTokens, outputTokens int64, cost float64, latencyMs int64) {
	attrs.SetLLMTokens(span, inputTokens, outputTokens, inputTokens+outputTokens)
	span.SetAttributes(
		attribute.Float64("llm.cost", cost),
		attribute.Int64(attrs.LatencyMs, latencyMs),
	)
}

// RecordLLMMetricsWithCost records LLM metrics with detailed cost breakdown
// Deprecated: Use attrs.SetLLMTokens() + attrs.SetLLMCost() from internal/telemetry/attributes instead
// This function is kept for backward compatibility and delegates to the new implementation
func RecordLLMMetricsWithCost(span trace.Span, inputTokens, outputTokens int64, inputCost, outputCost, totalCost float64, latencyMs int64) {
	// Use centralized setters
	attrs.SetLLMTokens(span, inputTokens, outputTokens, inputTokens+outputTokens)
	attrs.SetLLMCost(span, inputCost, outputCost, totalCost)
	span.SetAttributes(
		attribute.Float64("llm.cost", totalCost), // Backward compatibility
		attribute.Int64(attrs.LatencyMs, latencyMs),
	)

	// Add usage and cost details as JSON for Langfuse compatibility
	usageDetailsJSON := attrs.SerializeToJSON(map[string]int64{
		"input":  inputTokens,
		"output": outputTokens,
		"total":  inputTokens + outputTokens,
	})
	if usageDetailsJSON != "" {
		span.SetAttributes(attribute.String("llm.usage_details", usageDetailsJSON))
	}

	costDetailsJSON := attrs.SerializeToJSON(map[string]float64{
		"input":  inputCost,
		"output": outputCost,
		"total":  totalCost,
	})
	if costDetailsJSON != "" {
		span.SetAttributes(attribute.String("llm.cost_details", costDetailsJSON))
	}
}

// RecordStreamingMetrics records streaming-specific metrics on a span
// Deprecated: Use attrs.SetLLMStreamMetrics() from internal/telemetry/attributes instead
// This function is kept for backward compatibility and delegates to the new implementation
func RecordStreamingMetrics(span trace.Span, chunkCount int, firstChunkLatencyMs, totalLatencyMs int64) {
	attrs.SetLLMStreamMetrics(span, chunkCount, firstChunkLatencyMs, totalLatencyMs, 0)
}

// RecordError records an error on a span with proper status and classification
func RecordError(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetAttributes(attribute.Bool("error", true))
		span.SetStatus(codes.Error, err.Error())

		// Classify error and add structured metadata
		errorType, retryable := attrs.ClassifyError(err)
		attrs.SetErrorDetails(span, errorType, retryable, "")
	}
}

// AddFallbackEvent adds a fallback attempt event to a span
// Deprecated: Use StartFallbackSpan for hierarchical tracing
func AddFallbackEvent(span trace.Span, attempt int, provider string, reason string) {
	span.AddEvent("fallback.attempt", trace.WithAttributes(
		attribute.Int(attrs.FallbackAttempt, attempt),
		attribute.String(attrs.Provider, provider),
		attribute.String(attrs.FallbackReason, reason),
	))
}
