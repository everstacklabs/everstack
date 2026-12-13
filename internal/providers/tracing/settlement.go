package tracing

import (
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// The billing wrapper is inside the provider span. Its captured valuation
// wins even when the catalog has since changed, the price is unknown, or
// the stream ended before delivering usage. Only unmetered providers need
// a separate lookup.
func (m *TracingMiddleware) recordCost(span trace.Span, observed *inferenceusage.Recorder, model string, usage metrics.TokenUsage) metrics.CostDetails {
	for _, c := range observed.Calls() {
		if c.Provider != m.provider.Name() {
			continue
		}
		cost := c.Cost()
		attrs.SetLLMCatalogCost(span, cost)
		span.SetAttributes(attribute.String("billing.attempt_id", c.ID), attribute.String("llm.response.model", c.Model), attribute.Bool("cost.usage_estimated", c.Estimated))
		if cost.Priceable {
			span.SetAttributes(attribute.String("cost.source", c.Source))
		}
		return cost
	}
	attrs.SetLLMCatalogCost(span, cost)
	return cost
}
