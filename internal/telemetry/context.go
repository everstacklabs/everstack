package telemetry

import (
	"context"
	"encoding/json"
	"sync"

	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// TraceContext holds rich contextual information for tracing
type TraceContext struct {
	// Session and user tracking
	SessionID string
	UserID    string

	// Deployment metadata
	Release     string
	Environment string
	Tags        []string

	// Request metadata
	TraceName string
	Metadata  map[string]interface{}

	// Model parameters (for LLM requests)
	ModelParameters map[string]interface{}

	// Step tracking for execution ordering
	currentStep uint32
	mu          sync.Mutex // Protect step counter
}

// traceContextKeyType is a private type for trace context keys
type traceContextKeyType string

const traceContextKey traceContextKeyType = "trace_context"

// WithTraceContext adds trace context to the parent context
func WithTraceContext(parent context.Context, tc *TraceContext) context.Context {
	return context.WithValue(parent, traceContextKey, tc)
}

// GetTraceContext retrieves trace context from the context
func GetTraceContext(ctx context.Context) *TraceContext {
	if val := ctx.Value(traceContextKey); val != nil {
		if tc, ok := val.(*TraceContext); ok {
			return tc
		}
	}
	return &TraceContext{
		Metadata:        make(map[string]interface{}),
		ModelParameters: make(map[string]interface{}),
	}
}

// ApplyToSpan applies the trace context attributes to a span
// Now uses centralized attribute constants from the registry
func (tc *TraceContext) ApplyToSpan(span trace.Span) {
	if tc == nil {
		return
	}

	if tc.SessionID != "" {
		span.SetAttributes(attribute.String(attrs.TraceSessionID, tc.SessionID))
	}

	if tc.UserID != "" {
		span.SetAttributes(attribute.String(attrs.TraceUserID, tc.UserID))
	}

	if tc.TraceName != "" {
		span.SetAttributes(attribute.String(attrs.TraceName, tc.TraceName))
	}

	if len(tc.Tags) > 0 {
		// Store as JSON array string for ClickHouse compatibility
		if tagsJSON, err := json.Marshal(tc.Tags); err == nil {
			span.SetAttributes(attribute.String(attrs.TraceTags, string(tagsJSON)))
		}
	}

	if len(tc.Metadata) > 0 {
		if metadataJSON, err := json.Marshal(tc.Metadata); err == nil {
			span.SetAttributes(attribute.String(attrs.TraceMetadata, string(metadataJSON)))
		}
	}

	if len(tc.ModelParameters) > 0 {
		if paramsJSON, err := json.Marshal(tc.ModelParameters); err == nil {
			span.SetAttributes(attribute.String(attrs.LLMRequestModelParameters, string(paramsJSON)))
		}
	}
}

// SerializeToJSON serializes an object to JSON string, handling errors gracefully
// Deprecated: Use attrs.SerializeToJSON() from internal/telemetry/attributes instead
func SerializeToJSON(v interface{}) string {
	return attrs.SerializeToJSON(v)
}

// TruncateString truncates a string to maxLen with an indicator if truncated
// Deprecated: Use attrs.TruncateString() from internal/telemetry/attributes instead
func TruncateString(s string, maxLen int) string {
	return attrs.TruncateString(s, maxLen)
}

// SerializeAndTruncate serializes to JSON and truncates if needed (default 10KB)
// Deprecated: Use attrs.SerializeAndTruncate() from internal/telemetry/attributes instead
// The new version supports span-aware truncation limits via SpanType
func SerializeAndTruncate(v interface{}, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = 10 * 1024 // 10KB default
	}
	// Backward compatibility: use raw truncation instead of SpanType
	jsonStr := attrs.SerializeToJSON(v)
	return attrs.TruncateString(jsonStr, maxBytes)
}

// ExtractModelParameters extracts common model parameters into a map
func ExtractModelParameters(temperature *float64, maxTokens *int, topP *float64, stop []string) map[string]interface{} {
	params := make(map[string]interface{})

	if temperature != nil {
		params["temperature"] = *temperature
	}

	if maxTokens != nil {
		params["max_tokens"] = *maxTokens
	}

	if topP != nil {
		params["top_p"] = *topP
	}

	if len(stop) > 0 {
		params["stop"] = stop
	}

	return params
}

// BuildTraceContextFromRequest creates a TraceContext from common request parameters
func BuildTraceContextFromRequest(
	sessionID, userID, environment, release string,
	tags []string,
	metadata map[string]interface{},
) *TraceContext {
	if metadata == nil {
		metadata = make(map[string]interface{})
	}

	return &TraceContext{
		SessionID:       sessionID,
		UserID:          userID,
		Environment:     environment,
		Release:         release,
		Tags:            tags,
		Metadata:        metadata,
		ModelParameters: make(map[string]interface{}),
	}
}

// NextStep atomically increments and returns the next step number
func (tc *TraceContext) NextStep() uint32 {
	if tc == nil {
		return 0
	}
	tc.mu.Lock()
	defer tc.mu.Unlock()
	tc.currentStep++
	return tc.currentStep
}

// GetCurrentStep returns the current step number without incrementing
func (tc *TraceContext) GetCurrentStep() uint32 {
	if tc == nil {
		return 0
	}
	tc.mu.Lock()
	defer tc.mu.Unlock()
	return tc.currentStep
}
