package cost

import (
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/services/catalog"
)

// Calculator provides cost calculation for LLM API calls
type Calculator struct {
	catalog *catalog.Cache
}

// NewCalculator creates a new cost calculator with the given model catalog
func NewCalculator(catalogCache *catalog.Cache) *Calculator {
	return &Calculator{
		catalog: catalogCache,
	}
}

// Calculate computes the cost breakdown for a model invocation
// Handles token-based pricing with fallback for versioned models
func (c *Calculator) Calculate(provider, model string, inputTokens, outputTokens int64) *CostBreakdown {
	breakdown := &CostBreakdown{
		Provider:    provider,
		Model:       model,
		InputUnits:  inputTokens,
		OutputUnits: outputTokens,
		TotalUnits:  inputTokens + outputTokens,
		Unit:        UsageUnitTokens,
	}

	// Get catalog entry for provider
	if c.catalog == nil {
		return breakdown // Return zero costs if catalog not available
	}

	catalogEntry, exists := c.catalog.GetProvider(provider)
	if !exists || catalogEntry == nil {
		return breakdown
	}

	// Try exact model match first
	if modelDef, ok := c.catalog.GetModel(provider, model); ok {
		breakdown.InputPricePer1K = modelDef.InputCostPer1k
		breakdown.OutputPricePer1K = modelDef.OutputCostPer1k
		breakdown.InputCost = (float64(inputTokens) / 1000.0) * modelDef.InputCostPer1k
		breakdown.OutputCost = (float64(outputTokens) / 1000.0) * modelDef.OutputCostPer1k
		breakdown.TotalCost = breakdown.InputCost + breakdown.OutputCost
		return breakdown
	}

	// Fallback: Try prefix match for versioned models
	// e.g., "gpt-4o-mini-2024-07-18" → "gpt-4o-mini"
	for _, m := range catalogEntry.Models {
		if len(model) > len(m.Name) && strings.HasPrefix(model, m.Name) {
			// Check if the remaining part looks like a version (starts with -)
			remaining := model[len(m.Name):]
			if len(remaining) > 0 && remaining[0] == '-' {
				breakdown.InputPricePer1K = m.InputCostPer1k
				breakdown.OutputPricePer1K = m.OutputCostPer1k
				breakdown.InputCost = (float64(inputTokens) / 1000.0) * m.InputCostPer1k
				breakdown.OutputCost = (float64(outputTokens) / 1000.0) * m.OutputCostPer1k
				breakdown.TotalCost = breakdown.InputCost + breakdown.OutputCost
				breakdown.ModelInfo = fmt.Sprintf("%s → %s", model, m.Name)
				return breakdown
			}
		}
	}

	// No pricing found - return zero costs
	return breakdown
}

// CalculateFromUsage is a convenience method that accepts usage details
func (c *Calculator) CalculateFromUsage(provider, model string, usage UsageDetails) *CostBreakdown {
	inputTokens := usage["input"]
	outputTokens := usage["output"]
	return c.Calculate(provider, model, inputTokens, outputTokens)
}

// ValidateModel checks if a model exists in the catalog and returns pricing info
func (c *Calculator) ValidateModel(provider, model string) (inputPrice, outputPrice float64, found bool) {
	if c.catalog == nil {
		return 0, 0, false
	}

	// Try exact match
	if modelDef, ok := c.catalog.GetModel(provider, model); ok {
		return modelDef.InputCostPer1k, modelDef.OutputCostPer1k, true
	}

	// Try prefix match
	catalogEntry, exists := c.catalog.GetProvider(provider)
	if !exists || catalogEntry == nil {
		return 0, 0, false
	}

	for _, m := range catalogEntry.Models {
		if len(model) > len(m.Name) && strings.HasPrefix(model, m.Name) {
			remaining := model[len(m.Name):]
			if len(remaining) > 0 && remaining[0] == '-' {
				return m.InputCostPer1k, m.OutputCostPer1k, true
			}
		}
	}

	return 0, 0, false
}

// GetSupportedProviders returns a list of providers with pricing information
func (c *Calculator) GetSupportedProviders() []string {
	if c.catalog == nil {
		return nil
	}

	providers := c.catalog.GetAllProviders()
	names := make([]string, 0, len(providers))
	for _, p := range providers {
		names = append(names, p.Name)
	}
	return names
}

