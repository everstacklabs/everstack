package metrics

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/services/catalog"
)

// These pricing tests only read the published catalog. Parse it once for
// the package, including when the individual cases run in parallel.
var loadPricingCatalog = sync.OnceValues(func() (*catalog.Cache, error) {
	dir := filepath.Join("..", "..", "..", "cmd", "config", "gateway", "defaults")
	models, err := os.ReadFile(filepath.Join(dir, "models.yaml"))
	if err != nil {
		return nil, err
	}
	providers, err := os.ReadFile(filepath.Join(dir, "providers.yaml"))
	if err != nil {
		return nil, err
	}
	cache := catalog.NewCache()
	return cache, cache.Load(models, providers)
})

func newEmbeddedCatalogCalculator(t *testing.T) *CostCalculator {
	t.Helper()
	cache, err := loadPricingCatalog()
	if err != nil {
		t.Fatalf("load embedded catalog: %v", err)
	}
	return NewCostCalculatorFromCache(cache)
}

// Per-token USD rates from the 2.11.0 model files.
const (
	fable52Input  = 8.0 / 1e6
	fable52Output = 40.0 / 1e6
	fable5Input   = 10.0 / 1e6
	fable5Output  = 50.0 / 1e6
	haiku55Input  = 0.10 / 1e6
	haiku55Output = 0.50 / 1e6
	haiku55Read   = 0.01 / 1e6
	gpt62SolIn    = 2.0 / 1e6
	gpt62SolOut   = 10.0 / 1e6
)

func TestEmbeddedCatalogVariantSuffixPricesItsOwnModel(t *testing.T) {
	t.Parallel()
	calc := newEmbeddedCatalogCalculator(t)

	want := 1000*fable52Input + 100*fable52Output
	shorterSibling := 1000*fable5Input + 100*fable5Output
	for _, model := range []string{"claude-fable-5-2", "claude-fable-5-2[1m]"} {
		got := calc.CalculateCostWithCacheTokens("anthropic", model, 1000, 100, 0, 0)
		if !got.Priceable {
			t.Fatalf("%s: not priceable", model)
		}
		if closeEnough(got.EstimatedUSD, shorterSibling) {
			t.Fatalf("%s priced as claude-fable-5 (%.12f)", model, got.EstimatedUSD)
		}
		if !closeEnough(got.EstimatedUSD, want) {
			t.Fatalf("%s cost = %.12f, want %.12f", model, got.EstimatedUSD, want)
		}
	}

	// A dated snapshot still resolves to the longest catalog id it extends.
	got := calc.CalculateCostWithCacheTokens("anthropic", "claude-fable-5-2-20261109", 1000, 100, 0, 0)
	if !closeEnough(got.EstimatedUSD, want) {
		t.Fatalf("snapshot cost = %.12f, want %.12f", got.EstimatedUSD, want)
	}
}

func TestEmbeddedCatalogHaiku55LongContextTier(t *testing.T) {
	t.Parallel()
	calc := newEmbeddedCatalogCalculator(t)

	// 50K prompt tokens: standard rates.
	got := calc.CalculateCostWithCacheTokens("anthropic", "claude-haiku-5-5", 50_000, 1_000, 0, 0)
	if want := 50_000*haiku55Input + 1_000*haiku55Output; !closeEnough(got.EstimatedUSD, want) {
		t.Fatalf("50K cost = %.12f, want %.12f", got.EstimatedUSD, want)
	}

	// 150K prompt tokens: the whole request bills at 5x every rate.
	got = calc.CalculateCostWithCacheTokens("anthropic", "claude-haiku-5-5", 150_000, 1_000, 0, 0)
	if want := 5 * (150_000*haiku55Input + 1_000*haiku55Output); !closeEnough(got.EstimatedUSD, want) {
		t.Fatalf("150K cost = %.12f, want %.12f", got.EstimatedUSD, want)
	}

	// Inclusive input (the live Usage path): 60K fresh + 60K cache reads is a
	// 120K prompt, so cache reads count toward the 100K threshold.
	got = calc.CalculateCostWithCacheTokens("anthropic", "claude-haiku-5-5", 120_000, 1_000, 60_000, 0)
	if want := 5 * (60_000*haiku55Input + 60_000*haiku55Read + 1_000*haiku55Output); !closeEnough(got.EstimatedUSD, want) {
		t.Fatalf("inclusive 120K cost = %.12f, want %.12f", got.EstimatedUSD, want)
	}

	// Legacy CalculateCost (fresh-only Anthropic input, cache separate) keeps
	// its historical convention: the threshold is checked against fresh input
	// only, so the same 60K + 60K request stays at standard rates there.
	got = calc.CalculateCost("anthropic", "claude-haiku-5-5", 60_000, 1_000, 60_000)
	if want := 60_000*haiku55Input + 60_000*haiku55Read + 1_000*haiku55Output; !closeEnough(got.EstimatedUSD, want) {
		t.Fatalf("legacy 60K+60K cost = %.12f, want %.12f", got.EstimatedUSD, want)
	}
}

func TestEmbeddedCatalogGPT62SolLongContextTier(t *testing.T) {
	t.Parallel()
	calc := newEmbeddedCatalogCalculator(t)

	got := calc.CalculateCostWithCacheTokens("openai", "gpt-6.2-sol", 100_000, 1_000, 0, 0)
	if want := 100_000*gpt62SolIn + 1_000*gpt62SolOut; !closeEnough(got.EstimatedUSD, want) {
		t.Fatalf("100K cost = %.12f, want %.12f", got.EstimatedUSD, want)
	}

	// Over 272K: 2x input and 1.5x output for the whole request.
	got = calc.CalculateCostWithCacheTokens("openai", "gpt-6.2-sol", 300_000, 1_000, 0, 0)
	if want := 300_000*gpt62SolIn*2 + 1_000*gpt62SolOut*1.5; !closeEnough(got.EstimatedUSD, want) {
		t.Fatalf("300K cost = %.12f, want %.12f", got.EstimatedUSD, want)
	}
}

// A Bedrock cross-region inference profile id is never mapped to the base
// entry, because a regional profile can carry a premium over the global one.
// A profile with its own catalog entry is priced at that entry's rate. One
// without an entry resolves to nothing: zero cost and not priceable, so
// billing fails closed on a platform key rather than debiting zero.
func TestEmbeddedCatalogBedrockRegionalProfilePricing(t *testing.T) {
	t.Parallel()
	calc := newEmbeddedCatalogCalculator(t)

	base := calc.CalculateCostWithCacheTokens("aws-bedrock", "anthropic.claude-fable-5-2", 1000, 100, 0, 0)
	if want := 1000*0.0088/1000 + 100*0.044/1000; !base.Priceable || !closeEnough(base.EstimatedUSD, want) {
		t.Fatalf("base Bedrock cost = %.12f (priceable %v), want %.12f", base.EstimatedUSD, base.Priceable, want)
	}

	us := calc.CalculateCostWithCacheTokens("aws-bedrock", "us.anthropic.claude-fable-5-2", 1000, 100, 0, 0)
	if want := 1000*0.0088/1000 + 100*0.044/1000; !us.Priceable || !closeEnough(us.EstimatedUSD, want) {
		t.Fatalf("US profile cost = %.12f (priceable %v), want %.12f", us.EstimatedUSD, us.Priceable, want)
	}

	// The global profile has its own, lower rate; it must not inherit the base.
	global := calc.CalculateCostWithCacheTokens("aws-bedrock", "global.anthropic.claude-fable-5-2", 1000, 100, 0, 0)
	if want := 1000*0.008/1000 + 100*0.04/1000; !global.Priceable || !closeEnough(global.EstimatedUSD, want) {
		t.Fatalf("global profile cost = %.12f (priceable %v), want %.12f", global.EstimatedUSD, global.Priceable, want)
	}

	// No catalog entry for this profile, so it stays unpriced.
	missing := calc.CalculateCostWithCacheTokens("aws-bedrock", "eu.anthropic.claude-fable-5-2", 1000, 100, 0, 0)
	if missing.Priceable || missing.EstimatedUSD != 0 || missing.PricingModel != "unknown" {
		t.Fatalf("profile without an entry = %+v, want unpriced", missing)
	}
	if calc.IsPriced("aws-bedrock", "eu.anthropic.claude-fable-5-2") {
		t.Fatal("IsPriced(profile without an entry) = true, want false")
	}
}

// Bedrock serves the OpenAI GPT-6 models through inference profiles, each
// with its own rate and the same over-272K tier as first-party.
func TestEmbeddedCatalogBedrockOpenAIProfilePricing(t *testing.T) {
	t.Parallel()
	calc := newEmbeddedCatalogCalculator(t)

	us := calc.CalculateCostWithCacheTokens("aws-bedrock", "us.openai.gpt-6.2-sol", 100_000, 1_000, 0, 0)
	if want := 100_000*2.2/1e6 + 1_000*11.0/1e6; !us.Priceable || !closeEnough(us.EstimatedUSD, want) {
		t.Fatalf("US profile cost = %.12f (priceable %v), want %.12f", us.EstimatedUSD, us.Priceable, want)
	}

	global := calc.CalculateCostWithCacheTokens("aws-bedrock", "global.openai.gpt-6.2-sol", 100_000, 1_000, 0, 0)
	if want := 100_000*2.0/1e6 + 1_000*10.0/1e6; !global.Priceable || !closeEnough(global.EstimatedUSD, want) {
		t.Fatalf("global profile cost = %.12f (priceable %v), want %.12f", global.EstimatedUSD, global.Priceable, want)
	}

	// Over 272K: 2x input and 1.5x output for the whole request.
	long := calc.CalculateCostWithCacheTokens("aws-bedrock", "us.openai.gpt-6.2-sol", 300_000, 1_000, 0, 0)
	if want := 300_000*4.4/1e6 + 1_000*16.5/1e6; !closeEnough(long.EstimatedUSD, want) {
		t.Fatalf("long-prompt cost = %.12f, want %.12f", long.EstimatedUSD, want)
	}

	// The base id answers only on an endpoint the adapter does not call, so
	// it has no entry and stays unpriced.
	if calc.IsPriced("aws-bedrock", "openai.gpt-6.2-sol") {
		t.Fatal("IsPriced(base Bedrock OpenAI id) = true, want false")
	}
}

func TestStripDateSuffix(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"m-2026-09-30-preview":   "m",
		"m-2026-09-31-preview":   "m-2026-09-31-preview",
		"m-preview":              "m-preview",
		"gpt-4o-mini-2024-07-18": "gpt-4o-mini",
		"gpt-5-2025-08-07":       "gpt-5",
		"claude-opus-4-20250514": "claude-opus-4",
		"gpt-4o":                 "gpt-4o",
		"gpt-4.1-nano":           "gpt-4.1-nano",
	}
	for in, want := range cases {
		if got := stripDateSuffix(in); got != want {
			t.Errorf("stripDateSuffix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDatedSnapshotFallsBackToPricedBase(t *testing.T) {
	t.Parallel()
	cache := catalog.NewCache()
	yaml := `
providers:
  openai:
    name: openai
    models:
      - name: gpt-4o-mini
        input_cost_per_1k: 0.00015
        output_cost_per_1k: 0.0006
      - name: gpt-4o-mini-2024-07-18
  other:
    name: other
    models:
      - name: gpt-4o-mini-2024-07-18
`
	if err := cache.Load([]byte(yaml), []byte("providers:\n  openai:\n    name: openai\n  other:\n    name: other\n")); err != nil {
		t.Fatal(err)
	}
	calc := NewCostCalculatorFromCache(cache)
	got := calc.CalculateCostWithCacheTokens("openai", "gpt-4o-mini-2024-07-18", 1000, 1000, 0, 0)
	if !got.Priceable || !closeEnough(got.EstimatedUSD, 0.00075) {
		t.Fatalf("openai snapshot: %+v", got)
	}
	if !calc.IsPriced("openai", "gpt-4o-mini-2024-07-18") {
		t.Fatal("IsPriced false for priced base")
	}
	// Never cross providers.
	other := calc.CalculateCostWithCacheTokens("other", "gpt-4o-mini-2024-07-18", 1000, 1000, 0, 0)
	if other.Priceable || other.EstimatedUSD != 0 {
		t.Fatalf("other provider must stay unpriced: %+v", other)
	}
}

func TestEmbeddedCatalogPricesDatedOpenAIChatModels(t *testing.T) {
	calc := newEmbeddedCatalogCalculator(t)
	for _, model := range []string{"gpt-4o-mini-2024-07-18", "gpt-4.1-2025-04-14", "gpt-5-2025-08-07", "o3-2025-04-16"} {
		if !calc.IsPriced("openai", model) {
			t.Errorf("openai/%s is unpriceable", model)
		}
	}
}

// Bedrock and Vertex bill Claude Haiku 5.5 like the first-party API: a prompt
// over 100K tokens bills the whole request at 5x every rate. Bedrock regional
// ids (base and us.) carry AWS's 10% premium over global.
func TestEmbeddedCatalogHaiku55HostedLongContextTier(t *testing.T) {
	t.Parallel()
	calc := newEmbeddedCatalogCalculator(t)

	cases := []struct {
		provider, model string
		in, out         float64 // USD per token
	}{
		{"aws-bedrock", "anthropic.claude-haiku-5-5", 0.11e-6, 0.55e-6},
		{"aws-bedrock", "us.anthropic.claude-haiku-5-5", 0.11e-6, 0.55e-6},
		{"aws-bedrock", "global.anthropic.claude-haiku-5-5", 0.10e-6, 0.50e-6},
		{"vertex-ai", "claude-haiku-5-5@default", 0.10e-6, 0.50e-6},
	}
	for _, tc := range cases {
		short := calc.CalculateCostWithCacheTokens(tc.provider, tc.model, 50_000, 1_000, 0, 0)
		if want := 50_000*tc.in + 1_000*tc.out; !short.Priceable || !closeEnough(short.EstimatedUSD, want) {
			t.Errorf("%s/%s 50K cost = %.12f (priceable=%v), want %.12f", tc.provider, tc.model, short.EstimatedUSD, short.Priceable, want)
		}
		long := calc.CalculateCostWithCacheTokens(tc.provider, tc.model, 150_000, 1_000, 0, 0)
		if want := 5 * (150_000*tc.in + 1_000*tc.out); !closeEnough(long.EstimatedUSD, want) {
			t.Errorf("%s/%s 150K cost = %.12f, want %.12f", tc.provider, tc.model, long.EstimatedUSD, want)
		}
	}
}

func TestPricingRejectsUnlistedSiblingsAndInvalidSnapshotSuffixes(t *testing.T) {
	calc := newEmbeddedCatalogCalculator(t)
	for _, suffix := range []string{"-example-unlisted-version", "-2024-02-30", "-20251401", "[free]", "[1m]extra", "[1m][2m]", "--[1m]"} {
		model := "gpt-5.4-mini" + suffix
		if calc.IsPriced("openai", model) || calc.CalculateCostWithCacheTokens("openai", model, 100, 0, 0, 0).Priceable {
			t.Errorf("unlisted ID inherited a price: %q", model)
		}
	}
	for _, suffix := range []string{"-2024-02-29", "-20260228", "-[200k]", "-2024-02-29[1m]"} {
		if !calc.IsPriced("openai", "gpt-5.4-mini"+suffix) {
			t.Errorf("valid snapshot or context suffix %q lost its rate", suffix)
		}
	}
	if !calc.IsPriced("", "gpt-5.2-codex") {
		t.Error("exact openai model shadowed by shorter azure-openai sibling")
	}
	if calc.IsPriced("", "gpt-4o") {
		t.Error("ambiguous model assigned a provider")
	}
}

func TestEstimateCarriesMatchedRateWithoutInventingInvoice(t *testing.T) {
	calc := newEmbeddedCatalogCalculator(t)
	first := calc.CalculateCostWithCacheTokens("OPENAI", "gpt-5.4-mini-2026-07-17", 500, 50, 20, 0)
	next := calc.CalculateCostWithCacheTokens("openai", "gpt-5.4-mini", 2000, 0, 0, 0)
	if !first.Priceable || first.ResolvedProvider != "openai" || first.ResolvedModel != "gpt-5.4-mini" || first.RateVersion == "" || first.RateVersion != next.RateVersion || first.ActualUSD != 0 {
		t.Fatalf("catalog provenance or actual cost: %+v %+v", first, next)
	}
	rate := catalog.ModelDefinition{Name: "gpt", InputCostPer1k: 0.001}
	before := rateVersion("openai", &rate)
	rate.CacheWrite1hCostPer1k = 0.005
	if before == rateVersion("openai", &rate) {
		t.Fatal("rate revision not represented")
	}
}

func TestImpossibleCachePartitionIsNotChargeable(t *testing.T) {
	calc := newEmbeddedCatalogCalculator(t)
	for _, tc := range [][4]int{{-100, 10, 0, 0}, {100, -10, 0, 0}, {100, 10, 60, 41}, {100, 10, -1, 0}, {100, 10, 0, -1}} {
		if got := calc.CalculateCostWithCacheTokens("openai", "gpt-6-astra", tc[0], tc[1], tc[2], tc[3]); got.Priceable || got.EstimatedUSD != 0 {
			t.Errorf("invalid usage %v priced at %g", tc, got.EstimatedUSD)
		}
	}
}

func TestCacheLifetimeOnlyPricesTheReportedSubset(t *testing.T) {
	cache := catalog.NewCache()
	const fixture = `providers:
  custom:
    name: custom
    models:
      - name: llm
        input_cost_per_1k: 0.01
        cache_read_cost_per_1k: 0.001
        cache_write_cost_per_1k: 0.0125
        cache_write_1h_cost_per_1k: 0.02
        long_context_threshold_tokens: 999
        long_context_cache_multiplier: 2
`
	if err := cache.Load([]byte(fixture), []byte("providers:\n  custom:\n    name: custom\n")); err != nil {
		t.Fatal(err)
	}
	calc := NewCostCalculatorFromCache(cache)
	u := TokenUsage{Input: 1000, CacheRead: 100, CacheWrite: 500, CacheWrite1h: 300}
	g := calc.CalculateUsageCost("custom", "llm", u)
	if !g.Priceable || g.CachedTokens != 600 || !closeEnough(g.EstimatedUSD, .004+2*(.0001+.0025+.006)) {
		t.Fatalf("mixed cache rates: %+v", g)
	}
	if newEmbeddedCatalogCalculator(t).CalculateUsageCost("openai", "gpt-6-astra", u).Priceable {
		t.Fatal("silently substituted a standard write for a missing one-hour rate")
	}
	u.CacheWrite1h = 501
	if calc.CalculateUsageCost("custom", "llm", u).Priceable {
		t.Fatal("impossible duration split")
	}
}
