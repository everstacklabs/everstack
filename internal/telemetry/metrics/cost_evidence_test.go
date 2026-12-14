package metrics

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/services/catalog"
)

func TestBrokenSnapshotNeverInheritsAnotherPrice(t *testing.T) {
	cfg := []byte(`providers:
  edge:
    name: edge
    models:
      - name: text
        input_cost_per_1k: 0.03
      - name: text-2026-10-10
        input_cost_per_1k: 0.02
        output_cost_per_1k: -1
      - name: text-2026-11-11
        input_cost_per_1k: 0.02
        cache_read_cost_per_1k: .nan
      - name: text-2026-12-12
        input_cost_per_1k: 0.02
        long_context_threshold_tokens: -1
      - name: text-2026-09-09
`)
	cache := catalog.NewCache()
	if err := cache.Load(cfg, []byte("providers: {}")); err != nil {
		t.Fatal(err)
	}
	calc := NewCostCalculatorFromCache(cache)
	for _, model := range []string{"text-2026-10-10", "text-2026-11-11[1m]", "text-2026-12-12"} {
		if got := calc.CalculateUsageCost("edge", model, TokenUsage{Input: 1000}); calc.IsPriced("edge", model) || got.Priceable || got.EstimatedUSD != 0 {
			t.Errorf("%s has invalid pricing and was charged %g at %q", model, got.EstimatedUSD, got.ResolvedModel)
		}
	}
	for _, model := range []string{"text-2026-09-09", "text-2026-08-08"} {
		if got := calc.CalculateUsageCost("edge", model, TokenUsage{Input: 1000}); !got.Priceable || got.EstimatedUSD != .03 {
			t.Errorf("missing snapshot %s did not inherit base price: %+v", model, got)
		}
	}
}

func TestSameResolvedRateUsesTheSameLegacyReadFactor(t *testing.T) {
	cache := catalog.NewCache()
	if err := cache.Load([]byte(`providers:
  edge:
    name: edge
    models:
      - name: claude-test
        input_cost_per_1k: 0.01
`), []byte("providers: {}")); err != nil {
		t.Fatal(err)
	}
	calc := NewCostCalculatorFromCache(cache)
	usage := TokenUsage{Input: 1000, CacheRead: 1000}
	bare := calc.CalculateUsageCost("edge", "claude-test", usage)
	ref := calc.CalculateUsageCost("", "@edge/claude-test", usage)
	if !bare.Priceable || !ref.Priceable || bare.RateVersion != ref.RateVersion || bare.CachedCost != .001 || bare.CachedCost != ref.CachedCost {
		t.Fatalf("same resolved tariff with two names: bare %g qualified %g", bare.CachedCost, ref.CachedCost)
	}
}

func TestLegacyPartialSavingsComparesIdenticalPrompts(t *testing.T) {
	calc := newTestCalculator(t)
	for _, tc := range []struct {
		provider, model string
		input, cached   int
		want            float64
	}{
		{"anthropic", "claude-opus-5", 1000, 500, .00225},
		{"openai", "gpt-5.6-luna", 1500, 500, .00009},
	} {
		got := calc.CalculatePartialCacheSavings(tc.provider, tc.model, tc.input, 100, tc.cached)
		if !got.Priceable || !closeEnough(got.SavingsUSD, tc.want) {
			t.Errorf("%s saved %g want %g", tc.provider, got.SavingsUSD, tc.want)
		}
	}
}
