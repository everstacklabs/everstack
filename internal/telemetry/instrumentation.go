package telemetry

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// StartGatewaySpan starts a new trace span for gateway operations
// Follows Portkey/Bifrost pattern for LLM gateway tracing
func StartGatewaySpan(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	tracer := GetGlobalTracerProvider().Tracer("everstack-gateway")
	return tracer.Start(ctx, name, opts...)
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

// RecordLLMMetrics records LLM-specific metrics on a span
// Captures token usage, cost, and latency for LLM requests
func RecordLLMMetrics(span trace.Span, inputTokens, outputTokens int64, cost float64, latencyMs int64) {
	span.SetAttributes(
		attribute.Int64("tokens.input", inputTokens),
		attribute.Int64("tokens.output", outputTokens),
		attribute.Int64("tokens.total", inputTokens+outputTokens),
		attribute.Float64("cost", cost),
		attribute.Int64("latency_ms", latencyMs),
	)
}

// RecordError records an error on a span with proper status
func RecordError(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetAttributes(attribute.Bool("error", true))
	}
}

// AddFallbackEvent adds a fallback attempt event to a span
func AddFallbackEvent(span trace.Span, attempt int, provider string, reason string) {
	span.AddEvent("fallback.attempt", trace.WithAttributes(
		attribute.Int("attempt", attempt),
		attribute.String("provider", provider),
		attribute.String("reason", reason),
	))
}
