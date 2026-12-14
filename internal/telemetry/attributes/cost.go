package attributes

import (
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Mark a missing price explicitly. Zero is a real measurement for a gateway
// cache hit, and would suppress missing-cost indicators and poison averages.
func stampCatalogPrice(span trace.Span, cost metrics.CostDetails) bool {
	if !cost.Priceable || cost.EstimatedUSD <= 0 {
		if cost.InputTokens != 0 || cost.OutputTokens != 0 || cost.CachedTokens != 0 {
			span.SetAttributes(attribute.Bool("cost.unpriced", true))
		}
		return false
	}
	span.SetAttributes(
		attribute.String("cost.source", "catalog.native"),
		attribute.String("cost.provider", cost.ResolvedProvider),
		attribute.String("cost.model", cost.ResolvedModel),
		attribute.String("cost.rate_version", cost.RateVersion),
	)
	return true
}

// SetCatalogCost records the gateway estimate and its actual input/output
// split. A catalog lookup is never a provider-reported invoice amount.
func SetCatalogCost(span trace.Span, cost metrics.CostDetails) {
	if !stampCatalogPrice(span, cost) {
		return
	}
	SetCostDetails(span, cost.EstimatedUSD, 0, cost.SavingsUSD, cost.CarbonSavedGrams, cost.PricingModel)
	span.SetAttributes(attribute.Float64(CostInputUSD, cost.InputCost+cost.CachedCost), attribute.Float64(CostOutputUSD, cost.OutputCost))
}

// SetLLMCatalogCost records the same estimate on a provider generation.
func SetLLMCatalogCost(span trace.Span, cost metrics.CostDetails) {
	if stampCatalogPrice(span, cost) {
		SetLLMCost(span, cost.InputCost+cost.CachedCost, cost.OutputCost, cost.EstimatedUSD)
	}
}
