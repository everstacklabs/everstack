package eval_runner

import (
	"github.com/everstacklabs/everstack/internal/inferenceusage"
	"testing"

	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

func TestEvaluationResponseCost(t *testing.T) {
	calls := 0
	price := func(provider, model string, u metrics.TokenUsage, hit bool) inferenceusage.Call {
		calls++
		if provider != "test" || model != "actual" || hit || u != (metrics.TokenUsage{Input: 40, Output: 20, CacheRead: 12, CacheWrite: 3, CacheWrite1h: 2}) {
			t.Fatalf("price %s %s %+v", provider, model, u)
		}
		if calls > 1 {
			return inferenceusage.Call{Source: inferenceusage.SourceUnknown}
		}
		return inferenceusage.Call{Source: inferenceusage.SourceCatalog, USD: .002}
	}
	usage := map[string]any{"prompt_tokens": 40, "completion_tokens": 20, "prompt_tokens_details": map[string]any{"cache_read_tokens": 12, "cache_write_tokens": 3, "cache_write_1h_tokens": 2}}
	data := map[string]any{"model": "actual", "provider": "test", "usage": usage}
	if got := responseInference(data, price).GetEstimatedUsd(); got != .002 {
		t.Fatalf("priced %v", got)
	}
	if got := responseInference(data, price).EstimatedUsd; got != nil {
		t.Fatalf("unpriced %v", got)
	}
	for _, key := range []string{"prompt_tokens", "completion_tokens"} {
		v := usage[key]
		delete(usage, key)
		if got := responseInference(data, price).EstimatedUsd; got != nil {
			t.Fatalf("incomplete usage %v", got)
		}
		usage[key] = v
	}
	if calls != 2 {
		t.Fatal("priced incomplete usage")
	}
}
