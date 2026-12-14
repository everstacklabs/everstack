package modelusage

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

// costCall records the arguments the calculator was invoked with.
type costCall struct {
	called                         bool
	provider, model                string
	in, out, cacheRead, cacheWrite int
}

func (rec *costCall) price(attrs map[string]string, usd float64) {
	Enrich(attrs, "catalog.test", func(provider, model string, u metrics.TokenUsage) metrics.CostDetails {
		rec.called = true
		rec.provider, rec.model, rec.in, rec.out, rec.cacheRead, rec.cacheWrite = provider, model, u.Input, u.Output, u.CacheRead, u.CacheWrite
		return metrics.CostDetails{Priceable: usd > 0, EstimatedUSD: usd, ResolvedProvider: provider, ResolvedModel: model, RateVersion: "v1"}
	})
}

func TestEnrichSpanCost_ClaudeCodeSpan(t *testing.T) {
	rec, usd := &costCall{}, 0.0425
	attrs := map[string]string{
		"model":                 "claude-opus-4-8[1m]",
		"gen_ai.request.model":  "claude-opus-4-8[1m]",
		"gen_ai.system":         "anthropic",
		"input_tokens":          "2",
		"output_tokens":         "497",
		"cache_read_tokens":     "68095",
		"cache_creation_tokens": "588",
	}
	rec.price(attrs, usd)

	if !rec.called {
		t.Fatal("expected calculator to be called for an LLM span")
	}
	if rec.provider != "anthropic" || rec.model != "claude-opus-4-8[1m]" {
		t.Fatalf("wrong provider/model: %q / %q", rec.provider, rec.model)
	}
	if rec.in != 2+68095+588 || rec.cacheWrite != 588 || rec.out != 497 || rec.cacheRead != 68095 {
		t.Fatalf("wrong token counts: in=%d out=%d cacheRead=%d", rec.in, rec.out, rec.cacheRead)
	}
	if got := attrs["cost.estimated_usd"]; got != "0.0425" {
		t.Fatalf("cost.estimated_usd = %q, want %q", got, "0.0425")
	}
}

func TestEnrichSpanCost_ProviderInferredFromModel(t *testing.T) {
	rec, usd := &costCall{}, 0.01
	// No gen_ai.system / provider attribute — must infer "anthropic" from model.
	attrs := map[string]string{
		"model":        "claude-opus-4-8[1m]",
		"input_tokens": "100",
	}
	rec.price(attrs, usd)
	if rec.provider != "anthropic" {
		t.Fatalf("inferred provider = %q, want anthropic", rec.provider)
	}
}

func TestEnrichSpanCost_NoStampWhenGuardsFail(t *testing.T) {
	cases := map[string]map[string]string{
		"already priced (cost.estimated_usd)": {"model": "claude-opus-4-8", "input_tokens": "10", "cost.estimated_usd": "0.5"},
		"already priced (llm.cost.total)":     {"model": "claude-opus-4-8", "input_tokens": "10", "llm.cost.total": "0.5"},
		"no model":                            {"input_tokens": "10", "output_tokens": "20"},
		"no tokens":                           {"model": "claude-opus-4-8"},
	}
	for name, attrs := range cases {
		t.Run(name, func(t *testing.T) {
			rec, usd := &costCall{}, 1.23
			before := attrs["cost.estimated_usd"]
			rec.price(attrs, usd)
			if rec.called {
				t.Fatal("calculator should not be called when a guard short-circuits")
			}
			if attrs["cost.estimated_usd"] != before {
				t.Fatalf("cost.estimated_usd mutated: %q -> %q", before, attrs["cost.estimated_usd"])
			}
		})
	}
}

func TestEnrichSpanCost_NoStampWhenCatalogMiss(t *testing.T) {
	rec, usd := &costCall{}, 0.0 // model not in catalog -> zero
	attrs := map[string]string{"model": "some-unknown-model", "input_tokens": "100"}
	rec.price(attrs, usd)
	if _, ok := attrs["cost.estimated_usd"]; ok {
		t.Fatal("must not stamp a zero cost")
	}
}

func TestProviderFromModel(t *testing.T) {
	cases := map[string]string{
		"claude-opus-4-8[1m]": "anthropic",
		"gpt-4o":              "openai",
		"o3-mini":             "openai",
		"gemini-2.0-flash":    "google",
		"llama-3":             "meta",
		"unknown":             "",
	}
	for model, want := range cases {
		if got := InferProviderFromModel(model); got != want {
			t.Errorf("InferProviderFromModel(%q) = %q, want %q", model, got, want)
		}
	}
}

func TestTokenValidity(t *testing.T) {
	for _, invalid := range []string{"-1", "3.9", "nan", "inf", "9223372036854775808"} {
		attrs := map[string]string{"input_tokens": invalid, "model": "gpt-4o"}
		rec := &costCall{}
		rec.price(attrs, 1)
		if rec.called || attrs["cost.unpriced"] != "true" {
			t.Errorf("invalid count %q silently priced", invalid)
		}
	}
	if n, _, ok := count(map[string]string{"a": "", "b": "42.0"}, "a", "b"); !ok || n != 42 {
		t.Fatalf("whole float %d", n)
	}
	if n, _, ok := count(nil, "a"); !ok || n != 0 {
		t.Fatal("missing")
	}
}

func TestFirstNonEmpty(t *testing.T) {
	attrs := map[string]string{"a": "", "b": "x"}
	if got := First(attrs, "a", "b"); got != "x" {
		t.Errorf("got %q, want x", got)
	}
	if got := First(attrs, "missing"); got != "" {
		t.Errorf("got %q, want empty", got)
	}
}

func TestProviderPrecedenceAndDurationBuckets(t *testing.T) {
	for _, tc := range []struct{ key, final string }{{"gen_ai.system", "zhipu"}, {"gen_ai.provider.name", "anthropic"}, {"llm.provider", "anthropic"}} {
		attrs := map[string]string{tc.key: "anthropic", "gen_ai.response.model": "glm-4.7", "gen_ai.request.model": "claude", "llm.tokens.input": "100", "llm.tokens.cached": "90", "llm.tokens.cache_write": "70", "llm.tokens.cache_write_1h": "60"}
		var last string
		Enrich(attrs, "catalog.test", func(p, m string, u metrics.TokenUsage) metrics.CostDetails {
			last = p
			if m != "glm-4.7" || u.Input != 100 || u.CacheRead != 20 || u.CacheWrite != 70 || u.CacheWrite1h != 60 {
				t.Fatalf("wrong usage: %s %+v", m, u)
			}
			return metrics.CostDetails{Priceable: p == "zhipu", EstimatedUSD: .02}
		})
		if last != tc.final {
			t.Errorf("%s: got %q want %q", tc.key, last, tc.final)
		}
	}
}

func TestCatalogRequiresACompleteInputOutputSplit(t *testing.T) {
	if u := Tokens(map[string]string{"llm.tokens.output": "2", "reasoning_tokens": "20"}); u.Output != 2 || u.Reasoning != 0 {
		t.Errorf("reasoning is a subset of output: %+v", u)
	}
	calculator := func(_, _ string, _ metrics.TokenUsage) metrics.CostDetails {
		return metrics.CostDetails{Priceable: true, EstimatedUSD: 0.02}
	}
	for _, reported := range []string{"15", "3", "3.5", "-1"} {
		a := map[string]string{"llm.model": "m", "llm.tokens.input": "10", "llm.tokens.total": reported}
		Enrich(a, "catalog.test", calculator)
		if a["cost.unpriced"] != "true" || a["cost.estimated_usd"] != "" {
			t.Errorf("incorrectly priced %s total with 10 input: %v", reported, a)
		}
		a["cost_usd"] = "0.03"
		if amount, _, ok := Price(a); !ok || amount != .03 {
			t.Errorf("explicit price missing: %v", a)
		}
	}
}

func TestLegacyCostJSONUsesOnlyPresentNumericAmounts(t *testing.T) {
	for _, raw := range []string{`{"total":null}`, `{"input":5}`, `{"total":"5"}`, `{"total":-5}`, `{"total":5`} {
		if v, _, ok := Price(map[string]string{"llm.cost_details": raw}); ok {
			t.Errorf("%s produced price %g", raw, v)
		}
	}
	attrs := map[string]string{"llm.cost_details": `{"total":0,"currency":"USD"}`, "cost.estimated_usd": "1"}
	if v, key, ok := Price(attrs); !ok || key != "llm.cost_details" || v != 0 {
		t.Fatalf("legacy zero replaced by estimate: %v, %q, %v", v, key, ok)
	}
}

func TestSuppliedPricePriority(t *testing.T) {
	for _, raw := range []string{"0", "0.012"} {
		a := map[string]string{"llm.cost.total": "-2", "gen_ai.usage.cost": raw, "cost.estimated_usd": "0.035", "cost_usd": "NaN"}
		if v, key, ok := Price(a); !ok || key != "gen_ai.usage.cost" || (raw == "0" && v != 0) {
			t.Errorf("wrong supplied amount %v %v %v", v, key, ok)
		}
	}
}
