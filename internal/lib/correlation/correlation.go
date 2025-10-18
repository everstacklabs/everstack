package correlation

import (
	"context"
	"net/http"

	typeid "github.com/sumup/typeid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Constants for HTTP headers
const (
	CorrelationIDHeader = "x-correlation-id"
)

type correlationIDKey struct{}

// WithCorrelationID adds a correlation ID to the context
func WithCorrelationID(ctx context.Context, correlationID string) context.Context {
	return context.WithValue(ctx, correlationIDKey{}, correlationID)
}

// GetCorrelationID retrieves the correlation ID from the context
// Returns an empty string if no correlation ID is found
func GetCorrelationID(ctx context.Context) string {
	correlationID, ok := ctx.Value(correlationIDKey{}).(string)
	if !ok {
		return ""
	}
	return correlationID
}

type CorrelationPrefix struct{}

func (CorrelationPrefix) Prefix() string {
	return "corr"
}

type CorrelationID = typeid.Sortable[CorrelationPrefix]

// GenerateCorrelationID generates a random correlation ID using nanoid
func GenerateCorrelationID() CorrelationID {
	id, err := typeid.New[CorrelationID]()
	if err != nil {
		return CorrelationID{}
	}
	return id
}

// WithCorrelationIDTransport is an http.RoundTripper that adds the correlation ID
// from the context to outgoing HTTP requests
type WithCorrelationIDTransport struct {
	Base http.RoundTripper
}

// RoundTrip implements the http.RoundTripper interface
func (t *WithCorrelationIDTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Get the correlation ID from the context
	correlationID := GetCorrelationID(req.Context())
	if correlationID != "" {
		// Add the correlation ID to the request headers.
		// It's important NOT to clone the request here, as `req.Clone` does not copy
		// the request body, which is necessary for the OIDC token exchange.
		// Modifying the request in place is safe because the OIDC library does not reuse it.
		req.Header.Set(CorrelationIDHeader, correlationID)

		// Add correlation ID as a span attribute if we have an active span
		span := trace.SpanFromContext(req.Context())
		if span.IsRecording() {
			span.SetAttributes(attribute.String("correlation_id", correlationID))
		}
	}

	// Use the base transport to perform the request
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}

	return base.RoundTrip(req)
}

// NewHTTPClientWithCorrelationID creates a new HTTP client that propagates correlation IDs
func NewHTTPClientWithCorrelationID() *http.Client {
	return &http.Client{
		Transport: &WithCorrelationIDTransport{
			Base: http.DefaultTransport,
		},
	}
}

// EnsureCorrelationID ensures that the context has a correlation ID
// If one doesn't exist, it generates a new one and adds it to the context
func EnsureCorrelationID(ctx context.Context) (context.Context, string) {
	correlationID := GetCorrelationID(ctx)
	if correlationID == "" {
		correlationID = GenerateCorrelationID().String()
		ctx = WithCorrelationID(ctx, correlationID)
		// Add correlation ID to the current span
		span := trace.SpanFromContext(ctx)
		if span.IsRecording() {
			span.SetAttributes(attribute.String("correlation_id", correlationID))
			span.AddEvent("Generated new correlation ID")
		}
	}
	return ctx, correlationID
}

// AddCorrelationIDToSpan adds the correlation ID as an attribute to the current span
func AddCorrelationIDToSpan(ctx context.Context, correlationID string) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.SetAttributes(attribute.String("correlation_id", correlationID))
	}
}
