package eval_runner

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

func TestEvaluationResponseCost(t *testing.T) {
	calls := 0
	price := func(provider, model string, in, out, read, write int) metrics.CostDetails {
		calls++
		if provider != "test" || model != "actual" || in != 40 || out != 20 || read != 12 || write != 3 {
			t.Fatalf("price %s %s %d %d %d %d", provider, model, in, out, read, write)
		}
		return metrics.CostDetails{Priceable: calls == 1, EstimatedUSD: .002}
	}
	usage := map[string]any{"prompt_tokens": 40, "completion_tokens": 20, "prompt_tokens_details": map[string]any{"cache_read_tokens": 12, "cache_write_tokens": 3}}
	data := map[string]any{"model": "actual", "provider": "test", "usage": usage}
	if got := responseCost(data, price); got != .002 {
		t.Fatalf("priced %v", got)
	}
	if got := responseCost(data, price); got != 0 {
		t.Fatalf("unpriced %v", got)
	}
	for _, key := range []string{"prompt_tokens", "completion_tokens"} {
		v := usage[key]
		delete(usage, key)
		if got := responseCost(data, price); got != 0 {
			t.Fatalf("incomplete usage %v", got)
		}
		usage[key] = v
	}
	if calls != 2 {
		t.Fatal("priced incomplete usage")
	}
}
