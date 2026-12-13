package eval_runner

import (
	"encoding/json"
	"math"
	"strings"

	gateway "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

// Estimate only the answer, excluding graders. Use the model returned by the
// gateway (a fallback can differ from the request) and its cache-aware prices.
// Without a provider the catalog resolver requires an unambiguous match.
// A zero in the legacy cost column means unavailable, including pre-upgrade rows.
func responseCost(data map[string]any, price func(string, string, int, int, int, int) metrics.CostDetails) float64 {
	model, _ := data["model"].(string)
	provider, _ := data["provider"].(string)
	values, _ := data["usage"].(map[string]any)
	if strings.TrimSpace(model) == "" || values["prompt_tokens"] == nil || values["completion_tokens"] == nil {
		return 0
	}
	var usage gateway.Usage
	raw, err := json.Marshal(values)
	if err != nil || json.Unmarshal(raw, &usage) != nil || usage.PromptTokens < 0 || usage.CompletionTokens < 0 {
		return 0
	}
	cost := price(provider, model, usage.PromptTokens, usage.CompletionTokens, usage.CacheReadCount(), usage.CacheWriteCount())
	if !cost.Priceable || cost.EstimatedUSD <= 0 || math.IsNaN(cost.EstimatedUSD) || math.IsInf(cost.EstimatedUSD, 0) {
		return 0
	}
	return cost.EstimatedUSD
}
