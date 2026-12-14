package traces

import (
	"math"
	"testing"
	"time"
)

func TestDashboardUsageReplayClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces
		(Timestamp, TraceId, SpanId, ParentSpanId, SpanName, SpanAttributes)`)
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, parent, name string, attrs map[string]string) {
		attrs["tenant.id"] = "a"
		if err := batch.Append(now, "trace", id, parent, name, attrs); err != nil {
			t.Fatal(err)
		}
	}
	add("root", "", "gateway.chat", map[string]string{"cost_usd": "0.03", "llm.tokens.input": "10"})
	add("link", "root", "gateway.response.process", map[string]string{"cost_usd": "9", "llm.tokens.input": "99"})
	add("a", "link", "provider.x", map[string]string{"cost_usd": "0.03"})
	add("a", "link", "provider.x", map[string]string{"llm.tokens.input": "10", "llm.tokens.cached": "8"})
	// A separate priced-only span must never borrow the next ID's usage.
	add("b", "", "provider.y", map[string]string{"cost_usd": "0.01"})
	add("c", "", "provider.z", map[string]string{"llm.tokens.input": "20"})
	// The two measurements of one generation stay together even with
	// multiple identical replays of the price.
	add("d", "", "provider.x", map[string]string{"llm.tokens.output": "12", "llm.tokens.reasoning": "2"})
	for i := 0; i < 2; i++ {
		add("d", "", "provider.x", map[string]string{"cost_usd": "0.02"})
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	samples, args := requestSamplesSQL(metricsWindow{TenantID: "a", Start: now.Add(-time.Second), End: now.Add(time.Second)})
	var usd, input, output, cached, reasoning float64
	if err := conn.QueryRow(ctx, "SELECT cost,input_tokens,output_tokens,cached_tokens,reasoning_tokens FROM ("+samples+")", args...).Scan(&usd, &input, &output, &cached, &reasoning); err != nil {
		t.Fatal(err)
	}
	if math.Abs(usd-.06) > 1e-12 || input != 30 || output != 12 || cached != 8 || reasoning != 2 {
		t.Fatalf("got %g USD, %g in, %g out, %g reads, %g reasoning. Want 0.06 USD, 30, 12, 8, 2", usd, input, output, cached, reasoning)
	}
}
