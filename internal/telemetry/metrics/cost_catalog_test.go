package metrics

import (
	"os"
	"sort"
	"testing"

	"github.com/everstacklabs/everstack/internal/services/catalog"
)

func TestStripDateSuffix(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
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

// Lists every chat-capable model in the embedded catalog that still cannot be
// priced after the fallback. Run with -v to see the list.
func TestEmbeddedCatalogUnpriceableChatModels(t *testing.T) {
	models, err := os.ReadFile("../../../cmd/config/gateway/defaults/models.yaml")
	if err != nil {
		t.Fatal(err)
	}
	providers, err := os.ReadFile("../../../cmd/config/gateway/defaults/providers.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cache := catalog.NewCache()
	if err := cache.Load(models, providers); err != nil {
		t.Fatal(err)
	}
	calc := NewCostCalculatorFromCache(cache)
	var unpriced []string
	for provider := range cache.GetModelWhitelist() {
		defs, _ := cache.GetAllModels(provider)
		for _, def := range defs {
			chat := false
			for _, c := range def.Capabilities {
				if c == "chat" {
					chat = true
				}
			}
			if chat && !calc.IsPriced(provider, def.Name) {
				unpriced = append(unpriced, provider+"/"+def.Name)
			}
		}
	}
	sort.Strings(unpriced)
	t.Logf("%d unpriceable chat models:", len(unpriced))
	for _, n := range unpriced {
		t.Log(n)
	}
	for _, n := range unpriced {
		for _, snap := range []string{"openai/gpt-4o-mini-2024-07-18", "openai/gpt-4.1-2025-04-14", "openai/gpt-5-2025-08-07", "openai/o3-2025-04-16"} {
			if n == snap {
				t.Errorf("%s is still unpriceable", n)
			}
		}
	}
}
