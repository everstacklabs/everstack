package otlp

import (
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
	"math"
	"os"
	"strconv"
	"testing"
)

func TestCatalogPricesImportedSpans(t *testing.T) {
	buf := func(name string) []byte {
		b, e := os.ReadFile("../../../../cmd/config/gateway/defaults/" + name + ".yaml")
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	c := catalog.NewCache()
	if e := c.Load(buf("models"), buf("providers")); e != nil {
		t.Fatal(e)
	}
	metrics.SetGlobalCalculator(metrics.NewCostCalculatorFromCache(c))
	defer metrics.SetGlobalCalculator(nil)
	for _, x := range []struct {
		name, model, k, v string
		want              float64
	}{
		{"standard_read", "gpt-5.4-mini", "gen_ai.usage.cache_read.input_tokens", "9000", 0.001425},
		{"legacy_read_control", "gpt-5.4-mini", "gen_ai.usage.cache_read_input_tokens", "9000", 0.001425},
		{"standard_write", "gpt-6-astra", "gen_ai.usage.cache_creation.input_tokens", "9000", 0.1225},
		{"legacy_write", "gpt-6-astra", "gen_ai.usage.cache_creation_input_tokens", "9000", 0.1225},
		{"supplied_actual", "gpt-5.4-mini", "cost.actual_usd", "0.0007", 0},
		{"supplied_actual_free", "gpt-5.4-mini", "cost.actual_usd", "0", 0},
		{"explicit_cost_preserved", "gpt-5.4-mini", "cost_usd", "0.001", 0},
		{"alternative_cost_preserved", "gpt-5.4-mini", "gen_ai.usage.cost", "0.001", 0},
		{"explicit_estimate_control", "gpt-5.4-mini", "cost.estimated_usd", "0.001", 0.001},
		{"preserve_free", "gpt-6-astra", "cost_usd", "0", 0},
		{"unknown_model_control", "no-such-model", "gen_ai.usage.cache_read.input_tokens", "9000", 0},
	} {
		t.Run(x.name, func(t *testing.T) {
			attrs := map[string]string{"gen_ai.request.model": x.model, "gen_ai.provider.name": "openai", "gen_ai.usage.input_tokens": "10000", x.k: x.v}
			enrichSpanCost(attrs)
			if x.want == 0 {
				if _, has := attrs["cost.estimated_usd"]; has {
					t.Fatalf("invented estimate: %v", attrs)
				}
			}
			if x.k == "cost.actual_usd" || x.k == "cost_usd" || x.k == "gen_ai.usage.cost" {
				if attrs[x.k] != x.v || attrs["cost.source"] != x.k {
					t.Errorf("lost supplied cost: %v", attrs)
				}
			} else if x.want > 0 && x.k != "cost.estimated_usd" {
				if attrs["cost.rate_version"] == "" || attrs["cost.source"] != "catalog.ingest" || attrs["cost.provider"] != "openai" || attrs["cost.model"] != x.model {
					t.Errorf("missing provenance: %v", attrs)
				}
			}
			got, _ := strconv.ParseFloat(attrs["cost.estimated_usd"], 64)
			if math.Abs(got-x.want) > 1e-10 {
				t.Errorf("estimated_usd %.9f, expected %.9f (zero means no extra estimate)", got, x.want)
			}
		})
	}
}
