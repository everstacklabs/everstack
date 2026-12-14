package modelusage

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

func TestAttributionCrossesUnmeasuredSpans(t *testing.T) {
	for _, link := range []Span{
		{"middle", "root", "router", nil},
		{"middle", "root", "gateway.response.process", map[string]string{"llm.tokens.input": "99", "cost_usd": "9"}},
	} {
		spans := []Span{
			{"root", "", "gateway.chat", map[string]string{"llm.tokens.input": "10", "cost_usd": "0.01"}},
			link,
			{"child", "middle", "provider.x", map[string]string{"llm.tokens.input": "10", "cost_usd": "0.01"}},
		}
		if got := Attribute(spans); got.USD != .01 || got.Priced != 1 || got.Tokens != 10 {
			t.Errorf("intermediate %q disconnected the provider: %+v", link.Name, got)
		}
	}
}

func TestAttributePricesEachCall(t *testing.T) {
	price := func(provider, model string, u metrics.TokenUsage) metrics.CostDetails {
		if provider == "openai" && model == "gpt-4o" {
			return metrics.CostDetails{Priceable: true, EstimatedUSD: 0.01}
		}
		if provider == "zhipu" && model == "glm-4.7" {
			return metrics.CostDetails{Priceable: true, EstimatedUSD: 0.02}
		}
		return metrics.CostDetails{}
	}
	spans := []Span{
		{"root", "", "gateway.chat", map[string]string{"cost.estimated_usd": ".01", "llm.tokens.input": "10"}},
		{"processing", "root", "gateway.response.process", map[string]string{"llm.response.model": "gpt-4o", "provider": "openai", "llm.tokens.input": "10"}},
		{"first", "root", "provider.openai", map[string]string{"llm.model": "gpt-4o", "llm.tokens.input": "10"}},
		{"second", "root", "provider.zhipu", map[string]string{"gen_ai.system": "anthropic", "model": "glm-4.7", "input_tokens": "1", "cache_creation_tokens": "9"}},
		{"third", "root", "provider.local", map[string]string{"model": "missing", "llm.tokens.input": "200"}},
		{"second", "root", "provider.zhipu", map[string]string{"model": "glm-4.7", "input_tokens": "10"}},
		{"sibling", "root", "agent.turn.2", map[string]string{"llm.cost_details": `{"total":0.03}`}},
	}
	g := attribute(spans, price)
	if g.Priced != 3 || g.Unpriced != 1 || g.USD != .06 || g.Tokens != 220 || spans[0].Attrs["cost.included"] != "false" || spans[4].Attrs["cost.unpriced"] != "true" {
		t.Fatalf("got %+v; spans %+v", g, spans)
	}
	if again := attribute(spans, price); g != again {
		t.Fatalf("query result unstable: %+v vs %+v", g, again)
	}
}

func TestMeasuredZeroAndUnavailableAreDifferent(t *testing.T) {
	root := Span{"root", "", "gateway.chat", map[string]string{"cost.estimated_usd": "1"}}
	zero := Span{"a", "root", "provider.x", map[string]string{"llm.tokens.input": "100", "cost_usd": "0"}}
	unknown := Span{"b", "root", "provider.y", map[string]string{"llm.tokens.input": "20"}}
	if g := Attribute([]Span{root, unknown}); g.USD != 1 || g.Priced != 1 || g.Unpriced != 0 {
		t.Fatalf("wrapper fallback: %+v", g)
	}
	if g := Attribute([]Span{root, zero, unknown}); g.USD != 0 || g.Priced != 1 || g.Unpriced != 1 {
		t.Fatalf("zero and missing: %+v", g)
	}
}
