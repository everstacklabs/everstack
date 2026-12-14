package v1

import (
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/telemetry/traceoverlays"
	"testing"
)

func TestRichTraceAttributionAndCustomPrecision(t *testing.T) {
	spans := []query.SpanReadModel{
		{SpanID: "r", SpanName: "gateway.chat", SpanAttributes: map[string]string{"llm.cost.total": "0.01"}},
		{SpanID: "a", ParentSpanID: "r", SpanName: "provider.openai.chat", SpanAttributes: map[string]string{"cost_usd": "0.00000025", "gen_ai.usage.input_tokens": "100"}},
		{SpanID: "b", ParentSpanID: "r", SpanName: "provider.local", SpanAttributes: map[string]string{"llm.tokens.input": "100"}},
	}
	result := transformToRichTrace("mixed", spans)
	if result.TotalCost != 0.00000025 || result.PricedSpanCount != 1 || result.UnpricedSpanCount != 1 || result.Observations[1].GetTotalCost() != result.TotalCost || result.Observations[1].GetInputTokens() != 100 {
		t.Errorf("rich trace lost call prices or coverage counts: %v", result)
	}
	tiny := 0.00000025
	if got := customObservationToSpan(&traceoverlays.Observation{TotalCost: &tiny}).SpanAttributes["llm.cost.total"]; got != "0.00000025" {
		t.Errorf("rounded tiny custom amount %q", got)
	}
	enhanced := spanToEnhancedObservation(&spans[1])
	if enhanced.GetTotalCost() != tiny || enhanced.GetInputTokens() != 100 {
		t.Errorf("enhanced observation: %v", enhanced)
	}
	for _, tr := range []*query.TraceReadModel{{PricedSpanCount: 1}, {UnpricedSpanCount: 1}} {
		pb := toProtoTrace(tr)
		if pb.PricedSpanCount != tr.PricedSpanCount || pb.UnpricedSpanCount != tr.UnpricedSpanCount || traceFingerprint(tr) == traceFingerprint(&query.TraceReadModel{}) {
			t.Fatal("coverage lost on list or live tail")
		}
	}
}
