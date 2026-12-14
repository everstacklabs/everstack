package tracing

import (
	"context"
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"github.com/everstacklabs/everstack/internal/telemetry/modelusage"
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
	cost := observed.CatalogCost(m.provider.Name(), model, usage)
	attrs.SetLLMCatalogCost(span, cost)
	return cost
}

func settledUsage(observed *inferenceusage.Recorder, provider string) (*gw.Usage, string) {
	for _, c := range observed.Calls() {
		if c.Provider != provider {
			continue
		}
		u := &gw.Usage{Provider: c.Provider, PromptTokens: c.Input, CompletionTokens: c.Output, TotalTokens: c.Input + c.Output, Estimated: c.Estimated}
		if c.CacheRead+c.CacheWrite > 0 {
			u.PromptDetails = &gw.TokenDetails{CachedTokens: c.CacheRead + c.CacheWrite, CacheReadTokens: c.CacheRead, CacheWriteTokens: c.CacheWrite, CacheWrite1hTokens: c.CacheWrite1h}
		}
		return u, c.Model
	}
	return nil, ""
}

func measuredUsage(u *gw.Usage) bool {
	return u != nil && !u.Estimated && !u.InvalidTokenCounts && u.PromptTokens >= 0 && u.CompletionTokens >= 0 &&
		(u.PromptTokens > 0 || u.CompletionTokens > 0)
}

// An error changes the span status, not the work a provider already
// reported. Do not capture a failed response payload or guess at usage.
func (m *TracingMiddleware) recordPartialUsage(ctx context.Context, span trace.Span, observed *inferenceusage.Recorder, model string, usage *gw.Usage) {
	if actual, served := settledUsage(observed, m.provider.Name()); actual != nil {
		usage, model = actual, served
	} else if !measuredUsage(usage) {
		return
	}
	if usage.PromptTokens <= 0 && usage.CompletionTokens <= 0 {
		return
	}
	attrs.SetLLMTokens(span, int64(usage.PromptTokens), int64(usage.CompletionTokens), int64(usage.PromptTokens)+int64(usage.CompletionTokens))
	input, output := tokenBreakdowns(usage)
	if input != nil || output != nil {
		attrs.SetLLMTokenBreakdown(span, input, output, nil)
	}
	m.recordCost(span, observed, model, modelusage.FromChat(usage))
	span.SetAttributes(attribute.String(attrs.LLMResponseModel, model))
	m.setModelMetricsIdentity(span, ctx, model)
}
