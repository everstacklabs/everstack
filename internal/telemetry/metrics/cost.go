package metrics

import (
	"strings"

	"github.com/everstacklabs/everstack/internal/services/catalog"
)

// CostDetails contains comprehensive cost information
type CostDetails struct {
	EstimatedUSD     float64
	ActualUSD        float64
	SavingsUSD       float64
	PricingModel     string
	CarbonSavedGrams float64
	InputTokens      int
	OutputTokens     int
	CachedTokens     int // Number of tokens served from cache
}

// CostCalculator provides cost calculation using the model catalog
type CostCalculator struct {
	catalogService *catalog.Service
}

// NewCostCalculator creates a new cost calculator
func NewCostCalculator(catalogService *catalog.Service) *CostCalculator {
	return &CostCalculator{
		catalogService: catalogService,
	}
}

// CalculateCost calculates the cost for a request using the model catalog
// Parameters:
//   - provider: The provider name (e.g., "openai", "anthropic")
//   - model: The model name
//   - inputTokens: Number of input tokens
//   - outputTokens: Number of output tokens
//   - cachedTokens: Number of input tokens served from cache (optional, 0 if not applicable)
func (cc *CostCalculator) CalculateCost(provider, model string, inputTokens, outputTokens, cachedTokens int) CostDetails {
	// Get model from catalog
	modelDef, found := cc.catalogService.GetModels().GetModel(provider, model)
	if !found {
		// Fallback to default pricing
		return fallbackCalculateCost(model, inputTokens, outputTokens, cachedTokens)
	}

	// Calculate costs
	// Prices in catalog are per 1k tokens, convert to per-token
	inputPricePerToken := modelDef.InputCostPer1k / 1000.0
	outputPricePerToken := modelDef.OutputCostPer1k / 1000.0

	// Cached tokens typically cost 50% less (OpenAI prompt caching model)
	cachedPricePerToken := inputPricePerToken * 0.5

	// Non-cached input tokens use regular input price
	nonCachedInputTokens := inputTokens - cachedTokens
	if nonCachedInputTokens < 0 {
		nonCachedInputTokens = 0
	}

	inputCost := float64(nonCachedInputTokens) * inputPricePerToken
	cachedCost := float64(cachedTokens) * cachedPricePerToken
	outputCost := float64(outputTokens) * outputPricePerToken
	totalCost := inputCost + cachedCost + outputCost

	return CostDetails{
		EstimatedUSD:     totalCost,
		SavingsUSD:       0,
		PricingModel:     "pay_per_token",
		CarbonSavedGrams: 0, // Not saved yet, only calculated for cache hits
		InputTokens:      inputTokens,
		OutputTokens:     outputTokens,
		CachedTokens:     cachedTokens,
	}
}

// CalculateCacheSavings calculates cost savings from cache hit
// For a complete cache hit, the entire response is served from cache
func (cc *CostCalculator) CalculateCacheSavings(provider, model string, inputTokens, outputTokens int) CostDetails {
	// Calculate what the cost would have been without cache
	fullCost := cc.CalculateCost(provider, model, inputTokens, outputTokens, 0)

	// For cache hits, actual cost is zero (or minimal retrieval cost)
	// Savings is the full estimated cost
	fullCost.ActualUSD = 0
	fullCost.SavingsUSD = fullCost.EstimatedUSD

	// Calculate carbon savings
	carbonIntensity := getCarbonIntensity(provider)
	totalTokens := inputTokens + outputTokens
	fullCost.CarbonSavedGrams = (float64(totalTokens) / 1000) * carbonIntensity

	return fullCost
}

// CalculatePartialCacheSavings calculates savings when some tokens are cached
// This is useful for prompt caching where part of the input is reused
func (cc *CostCalculator) CalculatePartialCacheSavings(provider, model string, inputTokens, outputTokens, cachedTokens int) CostDetails {
	// Calculate cost with cached tokens
	costWithCache := cc.CalculateCost(provider, model, inputTokens, outputTokens, cachedTokens)

	// Calculate what cost would have been without cache
	costWithoutCache := cc.CalculateCost(provider, model, inputTokens, outputTokens, 0)

	// Savings is the difference
	costWithCache.SavingsUSD = costWithoutCache.EstimatedUSD - costWithCache.EstimatedUSD

	// Calculate carbon savings for the cached portion
	carbonIntensity := getCarbonIntensity(provider)
	costWithCache.CarbonSavedGrams = (float64(cachedTokens) / 1000) * carbonIntensity

	return costWithCache
}

// getCarbonIntensity returns carbon intensity for a provider (grams CO2 per 1000 tokens)
// Based on provider data center locations and energy mix
func getCarbonIntensity(provider string) float64 {
	providerLower := strings.ToLower(provider)

	carbonMap := map[string]float64{
		"openai":    0.5,  // US-based, mixed energy
		"anthropic": 0.4,  // AWS regions with renewable energy
		"cohere":    0.45, // GCP with renewable energy
		"google":    0.3,  // GCP with high renewable percentage
		"meta":      0.5,  // Varies by hosting provider
		"mistral":   0.4,  // EU-based with renewable energy
	}

	if intensity, ok := carbonMap[providerLower]; ok {
		return intensity
	}
	return 0.5 // Default
}

// EstimateCarbonSavings estimates carbon savings from time saved
// Assumes average data center carbon intensity and GPU power consumption
func EstimateCarbonSavings(timeSavedMs int64, provider string) float64 {
	if timeSavedMs <= 0 {
		return 0
	}

	// GPU power consumption estimate
	// - Average GPU power: 300W for inference
	// - Average data center carbon intensity: 400g CO2/kWh
	// - Convert ms to hours, multiply by power, multiply by carbon intensity
	timeSavedHours := float64(timeSavedMs) / (1000 * 60 * 60)
	powerKWh := 0.3 * timeSavedHours // 300W = 0.3kW
	carbonGrams := powerKWh * 400    // 400g CO2/kWh

	return carbonGrams
}

// CalculateSpeedupFactor calculates how much faster a cached response is
func CalculateSpeedupFactor(cachedLatencyMs, normalLatencyMs float64) int {
	if cachedLatencyMs <= 0 || normalLatencyMs <= 0 {
		return 0
	}
	return int(normalLatencyMs / cachedLatencyMs)
}

// CalculateCacheEfficiency calculates cache efficiency percentage
func CalculateCacheEfficiency(cachedLatencyMs, normalLatencyMs float64) float64 {
	if normalLatencyMs <= 0 {
		return 0
	}
	timeSaved := normalLatencyMs - cachedLatencyMs
	efficiency := (timeSaved / normalLatencyMs) * 100

	if efficiency < 0 {
		return 0
	}
	if efficiency > 100 {
		return 100
	}

	return efficiency
}

// fallbackCalculateCost provides hardcoded pricing if catalog lookup fails.
// Prices per 1K tokens, updated to approximate current rates (2025).
func fallbackCalculateCost(model string, inputTokens, outputTokens, cachedTokens int) CostDetails {
	// Default pricing (mid-range model estimate)
	inputPrice := 0.002  // $2 per 1M tokens = $0.002 per 1k
	outputPrice := 0.006 // $6 per 1M tokens = $0.006 per 1k
	cachedPrice := 0.001 // 50% discount

	// Model-specific overrides
	modelLower := strings.ToLower(model)
	switch {
	case strings.Contains(modelLower, "gpt-4o-mini"):
		inputPrice = 0.00015
		outputPrice = 0.0006
		cachedPrice = 0.000075
	case strings.Contains(modelLower, "gpt-4o"):
		inputPrice = 0.0025
		outputPrice = 0.01
		cachedPrice = 0.00125
	case strings.Contains(modelLower, "gpt-4-turbo"), strings.Contains(modelLower, "gpt-4"):
		inputPrice = 0.01
		outputPrice = 0.03
		cachedPrice = 0.005
	case strings.Contains(modelLower, "gpt-3.5"):
		inputPrice = 0.0005
		outputPrice = 0.0015
		cachedPrice = 0.00025
	case strings.Contains(modelLower, "claude-3-opus"), strings.Contains(modelLower, "claude-opus"):
		inputPrice = 0.015
		outputPrice = 0.075
		cachedPrice = 0.0075
	case strings.Contains(modelLower, "claude-3.5-sonnet"), strings.Contains(modelLower, "claude-sonnet"):
		inputPrice = 0.003
		outputPrice = 0.015
		cachedPrice = 0.0015
	case strings.Contains(modelLower, "claude-3-haiku"), strings.Contains(modelLower, "claude-haiku"):
		inputPrice = 0.00025
		outputPrice = 0.00125
		cachedPrice = 0.000125
	case strings.Contains(modelLower, "o1"), strings.Contains(modelLower, "o3"):
		inputPrice = 0.015
		outputPrice = 0.06
		cachedPrice = 0.0075
	}

	nonCachedInputTokens := inputTokens - cachedTokens
	if nonCachedInputTokens < 0 {
		nonCachedInputTokens = 0
	}

	inputCost := (float64(nonCachedInputTokens) / 1000.0) * inputPrice
	cachedCost := (float64(cachedTokens) / 1000.0) * cachedPrice
	outputCost := (float64(outputTokens) / 1000.0) * outputPrice
	totalCost := inputCost + cachedCost + outputCost

	return CostDetails{
		EstimatedUSD:     totalCost,
		ActualUSD:        totalCost,
		SavingsUSD:       0,
		PricingModel:     "pay_per_token",
		CarbonSavedGrams: 0,
		InputTokens:      inputTokens,
		OutputTokens:     outputTokens,
		CachedTokens:     cachedTokens,
	}
}

// Global calculator instance (will be initialized with catalog service)
var globalCalculator *CostCalculator

// SetGlobalCalculator sets the global cost calculator instance
func SetGlobalCalculator(calculator *CostCalculator) {
	globalCalculator = calculator
}

// CalculateCost is a convenience function that uses the global calculator
// Falls back to simple calculation if global calculator is not set
func CalculateCost(provider, model string, inputTokens, outputTokens, cachedTokens int) CostDetails {
	if globalCalculator != nil {
		return globalCalculator.CalculateCost(provider, model, inputTokens, outputTokens, cachedTokens)
	}
	// Fallback if no catalog service is available
	return fallbackCalculateCost(model, inputTokens, outputTokens, cachedTokens)
}

// CalculateCacheSavings is a convenience function that uses the global calculator
func CalculateCacheSavings(provider, model string, inputTokens, outputTokens int) CostDetails {
	if globalCalculator != nil {
		return globalCalculator.CalculateCacheSavings(provider, model, inputTokens, outputTokens)
	}
	// Fallback
	details := fallbackCalculateCost(model, inputTokens, outputTokens, 0)
	details.ActualUSD = 0
	details.SavingsUSD = details.EstimatedUSD
	totalTokens := inputTokens + outputTokens
	details.CarbonSavedGrams = (float64(totalTokens) / 1000) * 0.5
	return details
}
