package inferenceusage

import (
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// CacheSavings estimates the avoided catalog price of gateway cache hits.
// Their actual model spend is zero even if we cannot value the avoided call.
type CacheSavings struct {
	USD       float64
	Unpriced  int
	AllCached bool
}

func EstimateCacheSavings(calls []Call) CacheSavings {
	s := CacheSavings{AllCached: len(calls) > 0}
	for _, c := range calls {
		if c.Source != SourceCache {
			s.AllCached = false
			continue
		}
		cost := metrics.CalculateUsageCost(c.Provider, c.Model, c.Tokens())
		if !cost.Priceable || c.Input == 0 && c.Output == 0 {
			s.Unpriced++
			continue
		}
		s.USD += cost.EstimatedUSD
	}
	return s
}

// AnnotateSpan mirrors the evidence for a request or turn on its wrapper.
// Provider children keep their individual measurements. A partial subtotal
// must never become a price for the aggregate token count.
func AnnotateSpan(span trace.Span, calls []Call) (t Total, savings CacheSavings) {
	if len(calls) == 0 {
		return t, savings
	}
	t = Sum(calls)
	provider, model := Identity(calls)
	span.SetAttributes(attribute.String(attrs.ModelServed, model), attribute.String(attrs.Provider, provider))
	attrs.SetLLMTokens(span, int64(t.Input), int64(t.Output), int64(t.Input+t.Output))
	if t.CacheRead+t.CacheWrite > 0 {
		attrs.SetLLMTokenBreakdown(span, &attrs.TokenBreakdown{
			CachedTokens: int64(t.CacheRead + t.CacheWrite), CacheReadTokens: int64(t.CacheRead), CacheWriteTokens: int64(t.CacheWrite), CacheWrite1hTokens: int64(t.CacheWrite1h),
		}, nil, nil)
	}
	savings = EstimateCacheSavings(calls)
	if savings.Unpriced > 0 {
		span.SetAttributes(attribute.Int("cost.unpriced_cached_calls", savings.Unpriced))
	}
	if savings.USD > 0 {
		span.SetAttributes(attribute.Float64(attrs.CostSavingsUSD, savings.USD))
	}
	for _, c := range calls {
		if c.Estimated {
			span.SetAttributes(attribute.Bool("cost.usage_estimated", true))
			break
		}
	}
	switch {
	case t.Unpriced > 0:
		span.SetAttributes(attribute.Bool("cost.unpriced", true), attribute.Int("cost.unpriced_calls", t.Unpriced), attribute.Float64("cost.known_subtotal_usd", t.USD))
	case savings.AllCached:
		attrs.SetCostDetails(span, 0, 0, savings.USD, 0, "cached")
		span.SetAttributes(attribute.String("cost.source", SourceCache))
	case len(calls) == 1:
		attrs.SetCatalogCost(span, calls[0].Cost())
	default:
		span.SetAttributes(attribute.String("cost.source", "catalog.aggregate"),
			attribute.Float64(attrs.CostEstimatedUSD, t.USD), attribute.Float64(attrs.CostInputUSD, t.InputUSD), attribute.Float64(attrs.CostOutputUSD, t.OutputUSD))
	}
	return t, savings
}
