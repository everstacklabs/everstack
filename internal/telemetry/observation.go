package telemetry

import (
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// ObservationType represents Langfuse observation types
type ObservationType string

const (
	ObservationTypeSpan       ObservationType = "SPAN"
	ObservationTypeGeneration ObservationType = "GENERATION"
	ObservationTypeEvent      ObservationType = "EVENT"
)

// ObservationLevel represents the severity/importance level
type ObservationLevel string

const (
	ObservationLevelDebug   ObservationLevel = "DEBUG"
	ObservationLevelDefault ObservationLevel = "DEFAULT"
	ObservationLevelWarning ObservationLevel = "WARNING"
	ObservationLevelError   ObservationLevel = "ERROR"
)

// WithObservationType adds observation type to span options
func WithObservationType(obsType ObservationType) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String(attrs.ObservationType, string(obsType)))
}

// WithObservationLevel adds observation level to span options
func WithObservationLevel(level ObservationLevel) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String(attrs.ObservationLevel, string(level)))
}

// SetObservationType sets the observation type on an existing span
func SetObservationType(span trace.Span, obsType ObservationType) {
	span.SetAttributes(attribute.String(attrs.ObservationType, string(obsType)))
}

// SetObservationLevel sets the observation level on an existing span
func SetObservationLevel(span trace.Span, level ObservationLevel) {
	span.SetAttributes(attribute.String(attrs.ObservationLevel, string(level)))
}

// DetermineObservationTypeFromSpanName infers observation type from span name
// This helps automatically classify existing spans
func DetermineObservationTypeFromSpanName(spanName string) ObservationType {
	switch {
	case len(spanName) > 9 && spanName[:9] == "provider.":
		return ObservationTypeGeneration
	case len(spanName) > 7 && spanName[:7] == "stream.":
		return ObservationTypeEvent
	case len(spanName) > 9 && spanName[:9] == "fallback.":
		return ObservationTypeSpan
	case len(spanName) > 8 && spanName[:8] == "gateway.":
		return ObservationTypeSpan
	default:
		return ObservationTypeSpan
	}
}

// DetermineObservationLevel determines the level based on error status
func DetermineObservationLevel(hasError bool, spanName string) ObservationLevel {
	if hasError {
		return ObservationLevelError
	}

	// Debug level for low-level spans
	if len(spanName) > 7 && spanName[:7] == "stream." {
		return ObservationLevelDebug
	}

	return ObservationLevelDefault
}

// WithStepNumber adds step number to span options for execution ordering
func WithStepNumber(step uint32) trace.SpanStartOption {
	return trace.WithAttributes(attribute.Int(attrs.StepNumber, int(step)))
}

// WithNodeName adds workflow node name to span options
func WithNodeName(node string) trace.SpanStartOption {
	return trace.WithAttributes(attribute.String(attrs.NodeName, node))
}

// SetStepNumber sets the step number on an existing span
func SetStepNumber(span trace.Span, step uint32) {
	span.SetAttributes(attribute.Int(attrs.StepNumber, int(step)))
}

// SetNodeName sets the node name on an existing span
func SetNodeName(span trace.Span, node string) {
	span.SetAttributes(attribute.String(attrs.NodeName, node))
}
