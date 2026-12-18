package metrics

import (
	"crypto/sha256"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/shopspring/decimal"
)

// CostDetails contains comprehensive cost information
type CostDetails struct {
	EstimatedUSD     float64
	ActualUSD        float64 // Reserved for provider-reported amounts.
	ResolvedProvider string
	ResolvedModel    string
	RateVersion      string // Fingerprint of the catalog entry and its rates.
	SavingsUSD       float64
	PricingModel     string
	CarbonSavedGrams float64
	InputTokens      int
	OutputTokens     int
	CachedTokens     int // CacheReadTokens + CacheWriteTokens

	// Cost split, in USD. Traces report input and output separately, so this
	// calculator has to expose the breakdown it already computes rather than
	// only the total. CachedCost includes cache reads and writes; InputCost
	// covers only the fresh, non-cached remainder.
	InputCost  float64
	CachedCost float64
	OutputCost float64

	// Priceable is true only when the model resolved in the catalog with a
	// positive input or output rate. A model missing from the catalog, or
	// listed with no rate at all, is not priceable: the wallet must never
	// serve it on a platform key, and never "debit zero" for it
	// (docs/design/prepaid-credits-v2.md section 5, "Unpriced models").
	//
	// Callers must check Priceable before recording a cost: when it is false,
	// EstimatedUSD and the split fields are 0 because the price is UNKNOWN,
	// not because the request was free. Write "unknown" (omit the cost), not 0.
	Priceable bool
}

// CostCalculator provides cost calculation using the model catalog
type CostCalculator struct {
	catalogService *catalog.Service
	catalogCache   *catalog.Cache
}

// NewCostCalculator creates a new cost calculator
func NewCostCalculator(catalogService *catalog.Service) *CostCalculator {
	return &CostCalculator{
		catalogService: catalogService,
	}
}

// NewCostCalculatorFromCache creates a calculator over an already-resolved
// catalog cache. Provider middleware is constructed with a cache rather than
// the catalog service, and previously had to use a separate calculator that
// knew nothing about cache pricing — so traces and billing disagreed on any
// cached request.
func NewCostCalculatorFromCache(catalogCache *catalog.Cache) *CostCalculator {
	return &CostCalculator{
		catalogCache: catalogCache,
	}
}

// Snapshot fixes the rate table for one dispatch. An absent catalog stays
// absent if the service is configured while the provider is responding.
func (cc *CostCalculator) Snapshot() *CostCalculator {
	return NewCostCalculatorFromCache(cc.models().Snapshot())
}

func GlobalCostSnapshot() *CostCalculator {
	return globalCalculator.Load().Snapshot()
}

// models resolves the model lookup, from whichever source this calculator was
// built with. Returns nil when neither is available.
func (cc *CostCalculator) models() *catalog.Cache {
	if cc == nil {
		return nil
	}
	if cc.catalogCache != nil {
		return cc.catalogCache
	}
	if cc.catalogService != nil {
		return cc.catalogService.GetModels()
	}
	return nil
}

// CalculateCost preserves the original API's provider-specific token-counting
// contract: Anthropic inputTokens is fresh-only and cachedTokens is separate;
// other providers report cachedTokens as a subset of inputTokens. New live
// Usage call sites should use CalculateCostWithCacheTokens, whose input is
// provider-neutral and inclusive.
func (cc *CostCalculator) CalculateCost(provider, model string, inputTokens, outputTokens, cachedTokens int) CostDetails {
	inclusiveInputTokens := inputTokens
	if cachedTokens > 0 && usesAnthropicCachePricing(provider, model) {
		inclusiveInputTokens += cachedTokens
	}
	result, _ := cc.calculateUsageCost(provider, model, TokenUsage{
		Input: inclusiveInputTokens, Output: outputTokens, CacheRead: cachedTokens,
	}, inputTokens)
	// Preserve the legacy result field as well as its input convention.
	result.InputTokens = inputTokens
	return result
}

// CalculateCostWithCacheTokens calculates request cost from the catalog using
// the gateway usage invariant: inputTokens is inclusive, while cache reads and
// writes are non-overlapping subsets of it. If the model is not found, cost is
// returned as zero rather than using hardcoded estimates.
func (cc *CostCalculator) CalculateCostWithCacheTokens(provider, model string, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int) CostDetails {
	return cc.CalculateUsageCost(provider, model, TokenUsage{
		Input: inputTokens, Output: outputTokens, CacheRead: cacheReadTokens, CacheWrite: cacheWriteTokens,
	})
}

// TokenUsage stores one call. Input includes all reads and writes. CacheWrite1h
// is the explicitly reported one-hour subset of CacheWrite, never an extra bucket.
type TokenUsage struct {
	Input, Output, CacheRead, CacheWrite, CacheWrite1h int
}

// Valid rejects malformed measurements before applying any rates.
func (u TokenUsage) Valid() bool {
	return u.Input >= 0 && u.Output >= 0 && u.CacheRead >= 0 && u.CacheWrite >= 0 &&
		u.CacheWrite1h >= 0 && u.CacheWrite1h <= u.CacheWrite &&
		u.CacheRead <= u.Input && u.CacheWrite <= u.Input-u.CacheRead
}

func (cc *CostCalculator) CalculateUsageCost(provider, model string, usage TokenUsage) CostDetails {
	cost, _ := cc.QuoteUsage(provider, model, usage)
	return cost
}

func CalculateUsageCost(provider, model string, usage TokenUsage) CostDetails {
	return globalCalculator.Load().CalculateUsageCost(provider, model, usage)
}

// QuoteUsage supplies both the trace breakdown and the unrounded amount
// for settlement. Keep the catalog decimals through markup. Converting a
// half-microdollar tie to binary floating point can round it down.
func (cc *CostCalculator) QuoteUsage(provider, model string, usage TokenUsage) (CostDetails, decimal.Decimal) {
	return cc.calculateUsageCost(provider, model, usage, usage.Input)
}

func (cc *CostCalculator) calculateUsageCost(provider, model string, usage TokenUsage, thresholdInputTokens int) (CostDetails, decimal.Decimal) {
	unknown := CostDetails{PricingModel: "unknown", InputTokens: usage.Input, OutputTokens: usage.Output}
	if !usage.Valid() {
		return unknown, decimal.Zero
	}
	unknown.CachedTokens = usage.CacheRead + usage.CacheWrite
	models := cc.models()
	if models == nil {
		return unknown, decimal.Zero
	}
	d, resolvedProvider, found := resolveCatalogModel(models, provider, model)
	if !found || !hasPrice(d) || (usage.CacheWrite1h > 0 && d.CacheWrite1hCostPer1k <= 0) {
		return unknown, decimal.Zero
	}

	// An omitted multiplier means the base rate. Long context applies to
	// the whole request, including the appropriate cache buckets.
	inputMultiplier, cacheMultiplier, outputMultiplier := 1.0, 1.0, 1.0
	if d.LongContextThresholdTokens > 0 && thresholdInputTokens > d.LongContextThresholdTokens {
		if d.LongContextInputMultiplier > 0 {
			inputMultiplier = d.LongContextInputMultiplier
		}
		if d.LongContextCacheMultiplier > 0 {
			cacheMultiplier = d.LongContextCacheMultiplier
		}
		if d.LongContextOutputMultiplier > 0 {
			outputMultiplier = d.LongContextOutputMultiplier
		}
	}
	// Rates are USD per thousand tokens. A decimal shift is exact even
	// for the smallest rates. Older catalogs omit explicit cache rates.
	part := func(tokens int, perThousand, multiplier float64) decimal.Decimal {
		if tokens == 0 || perThousand == 0 {
			return decimal.Zero
		}
		usd := decimal.NewFromFloat(perThousand).Mul(decimal.NewFromInt(int64(tokens))).Shift(-3)
		if multiplier != 1 {
			usd = usd.Mul(decimal.NewFromFloat(multiplier))
		}
		return usd
	}
	cachePart := func(tokens int, rate, legacyFactor float64) decimal.Decimal {
		if tokens == 0 || rate > 0 {
			return part(tokens, rate, cacheMultiplier)
		}
		return part(tokens, d.InputCostPer1k, cacheMultiplier).Mul(decimal.NewFromFloat(legacyFactor))
	}
	readFactor := 0.5
	if usesAnthropicCachePricing(resolvedProvider, d.Name) {
		readFactor = 0.1
	}
	input := part(usage.Input-unknown.CachedTokens, d.InputCostPer1k, inputMultiplier)
	output := part(usage.Output, d.OutputCostPer1k, outputMultiplier)
	cache := cachePart(usage.CacheRead, d.CacheReadCostPer1k, readFactor).
		Add(cachePart(usage.CacheWrite-usage.CacheWrite1h, d.CacheWriteCostPer1k, 1.25)).
		Add(part(usage.CacheWrite1h, d.CacheWrite1hCostPer1k, cacheMultiplier))
	total := input.Add(cache).Add(output)
	estimate := total.InexactFloat64()
	if math.IsInf(estimate, 0) || math.IsNaN(estimate) {
		return unknown, decimal.Zero
	}
	return CostDetails{
		Priceable:        true,
		ResolvedProvider: strings.ToLower(resolvedProvider),
		ResolvedModel:    d.Name,
		RateVersion:      rateVersion(resolvedProvider, d),
		EstimatedUSD:     estimate,
		PricingModel:     "pay_per_token",
		InputTokens:      usage.Input,
		OutputTokens:     usage.Output,
		CachedTokens:     unknown.CachedTokens,
		InputCost:        input.InexactFloat64(),
		CachedCost:       cache.InexactFloat64(),
		OutputCost:       output.InexactFloat64(),
	}, total
}

// RateVersion is independent of loading time and of edits to unrelated
// models. Bump the prefix if the fallback or tier calculation changes.
func rateVersion(provider string, d *catalog.ModelDefinition) string {
	identity := fmt.Sprintf("%q/%q:%g,%g,%g,%g,%g,%d,%g,%g,%g",
		strings.ToLower(provider), strings.ToLower(d.Name), d.InputCostPer1k, d.OutputCostPer1k,
		d.CacheReadCostPer1k, d.CacheWriteCostPer1k, d.CacheWrite1hCostPer1k,
		d.LongContextThresholdTokens, d.LongContextInputMultiplier,
		d.LongContextCacheMultiplier, d.LongContextOutputMultiplier)
	sum := sha256.Sum256([]byte(identity))
	return fmt.Sprintf("catalog-v3:%x", sum[:16])
}

// IsPriced reports whether provider/model resolves in the catalog with a
// positive rate, i.e. whether a platform-key attempt on it can be billed. It
// is the pre-dispatch check the billing middleware fails closed on.
func (cc *CostCalculator) IsPriced(provider, model string) bool {
	if cc == nil {
		return false
	}
	models := cc.models()
	if models == nil {
		return false
	}
	def, _, found := resolveCatalogModel(models, provider, model)
	return found && hasPrice(def)
}

func resolveCatalogModel(models *catalog.Cache, provider, model string) (*catalog.ModelDefinition, string, bool) {
	model = strings.TrimSpace(model)
	provider = strings.TrimSpace(provider)
	if strings.HasPrefix(model, "@") {
		if parts := strings.SplitN(strings.TrimPrefix(model, "@"), "/", 2); len(parts) == 2 {
			if provider == "" {
				provider = parts[0]
			}
			model = parts[1]
		}
	}

	// Routing also accepts arbitrary prefixes for capability lookup. Prices
	// may only be inherited by a context marker or a real calendar snapshot.
	id := contextVariantSuffix.ReplaceAllString(model, "")
	base := stripDateSuffix(id)
	lookup := func(providerName string) (*catalog.ModelDefinition, bool) {
		def, found := models.GetModel(providerName, model)
		if !found && id != model {
			def, found = models.GetModel(providerName, id)
		}
		// Only a missing snapshot or one with absent base rates inherits
		// pricing. An invalid explicit tariff must fail closed.
		if found && !validRates(def) {
			return def, true
		}
		if base != id && (!found || (def.InputCostPer1k == 0 && def.OutputCostPer1k == 0)) {
			if parent, ok := models.GetModel(providerName, base); ok && hasPrice(parent) {
				return parent, true
			}
		}
		return def, found
	}

	if provider != "" {
		definition, found := lookup(provider)
		return definition, provider, found
	}

	// Historical agent events did not persist a provider. Resolve an
	// unqualified model only when the catalog match is unique; ambiguous model
	// names remain unpriced rather than being attributed to the wrong vendor.
	var matchedDefinition *catalog.ModelDefinition
	matchedProvider := ""
	for _, providerName := range models.ModelProviders() {
		definition, found := lookup(providerName)
		if !found {
			continue
		}
		if matchedDefinition != nil {
			return nil, "", false
		}
		matchedDefinition = definition
		matchedProvider = providerName
	}
	return matchedDefinition, matchedProvider, matchedDefinition != nil
}

func hasPrice(def *catalog.ModelDefinition) bool {
	return validRates(def) && (def.InputCostPer1k > 0 || def.OutputCostPer1k > 0)
}

func validRates(def *catalog.ModelDefinition) bool {
	if def == nil || def.LongContextThresholdTokens < 0 {
		return false
	}
	for _, value := range [...]float64{
		def.InputCostPer1k, def.OutputCostPer1k, def.CacheReadCostPer1k, def.CacheWriteCostPer1k, def.CacheWrite1hCostPer1k,
		def.LongContextInputMultiplier, def.LongContextCacheMultiplier, def.LongContextOutputMultiplier,
	} {
		if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}

var (
	contextVariantSuffix = regexp.MustCompile(`(?i)-?\[[1-9][0-9]*[km]\]$`)
	dashedDateSuffix     = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)
	compactDateSuffix    = regexp.MustCompile(`-\d{8}$`)
)

// stripDateSuffix removes a trailing "-YYYY-MM-DD" or "-YYYYMMDD" snapshot
// marker. Returns the input unchanged when there is none.
func stripDateSuffix(model string) string {
	// Some providers append "-preview" to a full calendar snapshot.
	// Never strip it from an arbitrary product variant.
	snapshot := strings.TrimSuffix(model, "-preview")
	if loc := dashedDateSuffix.FindStringIndex(snapshot); loc != nil {
		if _, err := time.Parse("2006-01-02", snapshot[loc[0]+1:]); err == nil {
			return model[:loc[0]]
		}
	}
	if loc := compactDateSuffix.FindStringIndex(snapshot); loc != nil {
		if _, err := time.Parse("20060102", snapshot[loc[0]+1:]); err == nil {
			return model[:loc[0]]
		}
	}
	return model
}

// usesAnthropicCachePricing selects the historical 0.1x cache-read fallback
// for catalogs that do not publish an exact rate. It covers Claude served via
// any route; token counting itself is provider-neutral and always follows the
// inclusive gateway Usage contract.
func usesAnthropicCachePricing(provider, model string) bool {
	if strings.Contains(strings.ToLower(provider), "anthropic") {
		return true
	}
	model = strings.ToLower(model)
	if strings.HasPrefix(model, "@") {
		_, model, _ = strings.Cut(model, "/")
	}
	return strings.HasPrefix(model, "claude")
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
	if !costWithCache.Priceable {
		return costWithCache
	}
	// The original Anthropic input count excludes cache reads. Without
	// the cache those tokens would have been fresh input to the same call.
	if usesAnthropicCachePricing(provider, model) {
		inputTokens += cachedTokens
	}
	costWithoutCache := cc.CalculateCost(provider, model, inputTokens, outputTokens, 0)
	if !costWithoutCache.Priceable {
		return costWithCache
	}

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

// Global calculator instance (will be initialized with catalog service)
var globalCalculator atomic.Pointer[CostCalculator]

// SetGlobalCalculator sets the global cost calculator instance
func SetGlobalCalculator(calculator *CostCalculator) {
	globalCalculator.Store(calculator)
}

// CalculateCost is a convenience function that uses the global calculator.
// Returns zero cost if the global calculator is not set — the catalog is the
// single source of truth and we never fall back to hardcoded pricing.
func CalculateCost(provider, model string, inputTokens, outputTokens, cachedTokens int) CostDetails {
	if calculator := globalCalculator.Load(); calculator != nil {
		return calculator.CalculateCost(provider, model, inputTokens, outputTokens, cachedTokens)
	}
	// No catalog available — return zero cost rather than wrong cost
	return CostDetails{
		PricingModel: "unknown",
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
		CachedTokens: cachedTokens,
	}
}

// CalculateCostWithCacheTokens is the full cache-aware global cost helper.
// It keeps cache reads and writes separate so each catalog rate is applied to
// the correct subset of the inclusive prompt token count.
func CalculateCostWithCacheTokens(provider, model string, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int) CostDetails {
	return globalCalculator.Load().CalculateCostWithCacheTokens(provider, model, inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens)
}

// CalculateCacheSavings is a convenience function that uses the global calculator.
// Returns zero savings if the global calculator is not set.
func CalculateCacheSavings(provider, model string, inputTokens, outputTokens int) CostDetails {
	if calculator := globalCalculator.Load(); calculator != nil {
		return calculator.CalculateCacheSavings(provider, model, inputTokens, outputTokens)
	}
	return CostDetails{
		PricingModel: "unknown",
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
	}
}
