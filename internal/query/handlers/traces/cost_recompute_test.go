package traces

import (
	"slices"
	"testing"

	"github.com/everstacklabs/everstack/internal/query"
)

func TestAttributeSpansKeepsReportedSubtotalAndIdentifiesUnknown(t *testing.T) {
	spans := []query.SpanReadModel{
		{SpanID: "root", SpanName: "gateway.chat", SpanAttributes: map[string]string{"cost.estimated_usd": "0.5"}},
		{SpanID: "paid", ParentSpanID: "root", SpanName: "provider.openai", SpanAttributes: map[string]string{"cost_usd": "0.5", "llm.tokens.input": "50"}},
		{SpanID: "unknown", ParentSpanID: "root", SpanName: "provider.custom", SpanAttributes: map[string]string{"llm.tokens.input": "150", "llm.model": "unlisted"}},
	}
	var trace query.TraceReadModel
	applyUsage(&trace, AttributeSpans(spans))
	if trace.TotalCost != 0.5 || trace.InputTokens != 200 || trace.PricedSpanCount != 1 || trace.UnpricedSpanCount != 1 {
		t.Fatalf("incorrect aggregation: %+v", trace)
	}
	if spans[0].SpanAttributes["cost.included"] != "false" || spans[2].SpanAttributes["cost.unpriced"] != "true" {
		t.Fatal("missing attribution on query result")
	}
}

func TestUsageProjectionIsRestricted(t *testing.T) {
	keys, _ := usageKeys(map[string][]string{"cost": {"tenant.cost", "foo'bar"}, "unknown": {"body"}})
	if !slices.Contains(keys, "tenant.cost") || slices.Contains(keys, "foo'bar") || slices.Contains(keys, "body") || slices.Contains(keys, "llm.request.messages") {
		t.Fatalf("unsafe fields: %q", keys)
	}
}
