// Package modelusage is the common interpretation of an imported or native
// model-call span at ingestion, at query time and in spend alerts.
package modelusage

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

// Priority is significant. Prefer what was served, then the requested model.
// Bare coding-agent input_tokens excludes cache. Native and GenAI input include it.
var (
	ModelKeys     = []string{"gen_ai.response.model", "llm.response.model", "model.served", "model.resolved", "llm.model", "llm.model_name", "gen_ai.request.model", "llm.request.model", "model"}
	ProviderKeys  = []string{"llm.provider", "gen_ai.provider.name", "model.provider", "provider", "gen_ai.system", "llm.system"}
	InputKeys     = []string{"llm.tokens.input", "gen_ai.usage.input_tokens", "gen_ai.usage.prompt_tokens", "llm.token_count.prompt", "llm.usage.prompt_tokens", "input_token_count", "agent.tokens.input", "input_tokens"}
	OutputKeys    = []string{"llm.tokens.output", "gen_ai.usage.output_tokens", "gen_ai.usage.completion_tokens", "llm.token_count.completion", "llm.usage.completion_tokens", "output_token_count", "agent.tokens.output", "output_tokens"}
	TotalKeys     = []string{"llm.tokens.total", "gen_ai.usage.total_tokens", "llm.token_count.total", "llm.usage.total_tokens", "total_tokens", "total_token_count", "agent.tokens.total"}
	ReadKeys      = []string{"llm.tokens.cache_read", "gen_ai.usage.cache_read.input_tokens", "gen_ai.usage.cache_read_input_tokens", "llm.token_count.cache_read", "cache_read_tokens", "cache_read_input_tokens"}
	WriteKeys     = []string{"llm.tokens.cache_creation", "llm.tokens.cache_write", "gen_ai.usage.cache_creation.input_tokens", "gen_ai.usage.cache_write.input_tokens", "gen_ai.usage.cache_creation_input_tokens", "gen_ai.usage.cache_write_input_tokens", "llm.token_count.cache_write", "cache_creation_tokens", "cache_creation_input_tokens"}
	HourWriteKeys = []string{"llm.tokens.cache_write_1h", "cache_creation.ephemeral_1h_input_tokens"}
	ReasoningKeys = []string{"llm.tokens.reasoning", "gen_ai.usage.reasoning_tokens", "llm.token_count.reasoning", "reasoning_tokens"}
	// Older gateways copied their estimate into cost.actual_usd. Preserve
	// this field as supplied telemetry without claiming invoice evidence.
	CostKeys  = []string{"llm.cost.total", "cost_usd", "gen_ai.usage.cost", "cost.actual_usd", "cost.estimated_usd"}
	tokenKeys = slices.Concat(InputKeys, OutputKeys, TotalKeys, ReadKeys, WriteKeys, HourWriteKeys, ReasoningKeys, []string{"llm.tokens.cached"})
)

// SelectKeys is the allow-list for batch valuation. Never load prompts,
// responses, headers, or arbitrary metadata into a cost query.
func SelectKeys() []string {
	result := []string{"llm.cost_details", "llm.cost.currency", "observation.type", "span.type", "gen_ai.operation.name", "cost.pricing_model", "cost.unpriced", "cost.known_subtotal_usd", "cost.savings_usd", "cache.savings", "cost.unpriced_cached_calls", "cost.source", "cost.rate_version", "cost.provider", "cost.model"}
	return slices.Concat(result, ModelKeys, ProviderKeys, tokenKeys, CostKeys)
}

func First(attrs map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(attrs[k]); v != "" {
			return v
		}
	}
	return ""
}

// OTLP doubles such as "42.0" are common. Fractional counts, overflow and
// non-finite numbers are invalid measurements, never a reason to guess a cost.
func count(attrs map[string]string, keys ...string) (int, string, bool) {
	for _, k := range keys {
		raw := strings.TrimSpace(attrs[k])
		if raw == "" {
			continue
		}
		if n, err := strconv.Atoi(raw); err == nil {
			if n < 0 || n > math.MaxInt32 {
				return 0, k, false
			}
			return n, k, true
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || v < 0 || v > math.MaxInt32 || v != math.Trunc(v) {
			return 0, k, false
		}
		return int(v), k, true
	}
	return 0, "", true
}

type Measurement struct {
	metrics.TokenUsage
	Total, Reasoning int
	Valid, HasUsage  bool
	// A reported total cannot be reconciled with the input/output split.
	// Retain both readings but do not apply token rates to a partial call.
	Incomplete bool
}

// Tokens returns the inclusive input a rate calculator expects. Native
// llm.tokens.cached is an aggregate, used only when the split is absent.
func Tokens(attrs map[string]string) Measurement {
	in, ik, a := count(attrs, InputKeys...)
	out, _, b := count(attrs, OutputKeys...)
	read, rk, c := count(attrs, ReadKeys...)
	write, wk, d := count(attrs, WriteKeys...)
	hour, _, e := count(attrs, HourWriteKeys...)
	total, _, validTotal := count(attrs, TotalKeys...)
	reasoning, _, _ := count(attrs, ReasoningKeys...)
	if reasoning > out {
		reasoning = 0
	}
	if rk == "" {
		all, ak, ok := count(attrs, "llm.tokens.cached")
		if ak != "" {
			read = all - write
			c = ok && read >= 0
		}
	}
	if ik == "input_tokens" || (ik == "" && (strings.HasPrefix(rk, "cache_") || strings.HasPrefix(wk, "cache_"))) {
		in += read + write
	}
	u := metrics.TokenUsage{Input: in, Output: out, CacheRead: read, CacheWrite: write, CacheWrite1h: hour}
	valid := a && b && c && d && e && u.Valid()
	if total == 0 && valid {
		total = in + out
	}
	return Measurement{
		TokenUsage: u, Total: total, Reasoning: reasoning, Valid: valid,
		HasUsage:   total > 0 || in > 0 || out > 0 || read > 0 || write > 0 || !valid || !validTotal,
		Incomplete: !validTotal || total != in+out,
	}
}

// Price distinguishes a measured zero from a missing amount. A previous
// estimate cannot take precedence over a supplied amount, even when zero.
func Price(attrs map[string]string) (float64, string, bool) {
	for _, k := range CostKeys {
		raw := strings.TrimSpace(attrs[k])
		if currency := strings.TrimSpace(attrs["llm.cost.currency"]); k == "llm.cost.total" && currency != "" && !strings.EqualFold(currency, "USD") {
			continue
		}
		// Older writers only stored the serialized breakdown. Extract the
		// numeric literal so null, a string or a missing key cannot become a
		// measured zero. Other keys can include non-numeric metadata.
		if k == "llm.cost.total" && raw == "" && attrs["llm.cost_details"] != "" {
			var details struct {
				Total    json.RawMessage `json:"total"`
				Currency string          `json:"currency"`
			}
			if json.Unmarshal([]byte(attrs["llm.cost_details"]), &details) == nil {
				if currency := strings.TrimSpace(details.Currency); currency != "" && !strings.EqualFold(currency, "USD") {
					continue
				}
				raw, k = string(details.Total), "llm.cost_details"
			}
		}
		if raw != "" {
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			if v == 0 && (attrs["cost.unpriced"] == "true" || k == "cost.estimated_usd" && attrs["cost.pricing_model"] == "unknown") {
				continue
			}
			return v, k, true
		}
	}
	return 0, "", false
}

type Calculator func(string, string, metrics.TokenUsage) metrics.CostDetails

// Enrich modifies only the caller's attribute map. Readers use their local
// result maps, never an update to stored telemetry. Do not retry a known miss
// at a later, potentially different rate.
func Enrich(attrs map[string]string, source string, calculate Calculator) {
	if _, key, ok := Price(attrs); ok {
		if attrs["cost.source"] == "" {
			attrs["cost.source"] = key
		}
		return
	}
	if attrs["cost.unpriced"] == "true" {
		return
	}
	model := First(attrs, ModelKeys...)
	u := Tokens(attrs)
	if model == "" || !u.HasUsage {
		return
	}
	if !u.Valid || u.Incomplete || (u.Input == 0 && u.Output == 0) {
		attrs["cost.unpriced"] = "true"
		return
	}
	provider := First(attrs, ProviderKeys...)
	inferred := InferProviderFromModel(model)
	if provider == "" {
		provider = inferred
	}
	price := calculate(provider, model, u.TokenUsage)
	// gen_ai.system is a protocol hint on legacy coding-agent spans. It
	// can say "anthropic" for GLM. Never override a resolved provider ID.
	if !price.Priceable && inferred != "" && provider != inferred && First(attrs, "llm.provider", "gen_ai.provider.name", "model.provider", "provider") == "" {
		price = calculate(inferred, model, u.TokenUsage)
	}
	if !price.Priceable || price.EstimatedUSD <= 0 || math.IsInf(price.EstimatedUSD, 0) || math.IsNaN(price.EstimatedUSD) {
		attrs["cost.unpriced"] = "true"
		return
	}
	attrs["cost.estimated_usd"] = strconv.FormatFloat(price.EstimatedUSD, 'f', -1, 64)
	attrs["cost.source"] = source
	attrs["cost.model"] = price.ResolvedModel
	attrs["cost.provider"] = price.ResolvedProvider
	attrs["cost.rate_version"] = price.RateVersion
}

// InferProviderFromModel maps a model name to its provider when no provider
// attribute is available. Conservative prefix matching; returns "" when unknown
// so callers keep whatever provider attribute they already had.
func InferProviderFromModel(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case m == "":
		return ""
	case strings.HasPrefix(m, "glm"):
		return "zhipu"
	case strings.HasPrefix(m, "kimi"), strings.HasPrefix(m, "moonshot"):
		return "moonshot"
	case strings.HasPrefix(m, "claude"):
		return "anthropic"
	case strings.HasPrefix(m, "gpt"), strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"):
		return "openai"
	case strings.HasPrefix(m, "gemini"):
		return "google"
	case strings.HasPrefix(m, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(m, "mistral"), strings.HasPrefix(m, "mixtral"), strings.HasPrefix(m, "magistral"), strings.HasPrefix(m, "codestral"):
		return "mistral"
	case strings.HasPrefix(m, "llama"), strings.HasPrefix(m, "muse-"):
		return "meta"
	case strings.HasPrefix(m, "hy3"), strings.HasPrefix(m, "hy4"):
		return "tencent"
	case strings.HasPrefix(m, "grok"):
		return "xai"
	case strings.HasPrefix(m, "qwen"):
		return "alibaba"
	case strings.HasPrefix(m, "command"):
		return "cohere"
	}
	return ""
}
