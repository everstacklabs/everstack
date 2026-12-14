package traces

import (
	"math"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/query"
)

func TestCacheSavingsStaySeparateFromSpendClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := tenantCtx("ours")
	if err := conn.Exec(ctx, "ALTER TABLE otel_traces ADD COLUMN ScopeName String"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	batch, err := conn.PrepareBatch(ctx, "INSERT INTO otel_traces (Timestamp,TraceId,SpanId,ParentSpanId,SpanName,SpanAttributes)")
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, parent, name, tenant string, a map[string]string) {
		a["tenant.id"] = tenant
		if err := batch.Append(now, "trace", id, parent, name, a); err != nil {
			t.Fatal(err)
		}
	}
	add("run", "", "workflow.run", "ours", map[string]string{"cost.savings_usd": "0.06", "cost.estimated_usd": "0.02", "cost.unpriced_cached_calls": "1"})
	add("mid", "run", "gateway.response.process", "ours", map[string]string{"cost.savings_usd": "0.90"})
	for i := 0; i < 2; i++ {
		add("hit", "mid", "gateway.chat.completion", "ours", map[string]string{"cost.savings_usd": "0.03", "cost.estimated_usd": "0"})
	}
	add("second", "run", "agent.turn.1", "ours", map[string]string{"cost.savings_usd": " 0.03 "})
	add("second", "run", "agent.turn.1", "ours", map[string]string{"cost.estimated_usd": "0", "llm.tokens.input": "6"})
	add("miss", "run", "provider.openai", "ours", map[string]string{"cost_usd": "0.02"})
	add("absent", "run", "gateway.chat.completion", "ours", map[string]string{"cost.unpriced_cached_calls": "1", "cost.estimated_usd": "0"})
	add("foreign", "run", "gateway.chat.completion", "other", map[string]string{"cost.savings_usd": "55"})
	add("bad", "run", "gateway.chat.completion", "ours", map[string]string{"cost.savings_usd": "-0.12"})
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	check := func(path string, tr query.TraceReadModel) {
		t.Helper()
		if !(math.Abs(tr.TotalSavings-.06) < 1e-10) || tr.TotalCost != .02 || tr.TotalTokens != 6 {
			t.Errorf("%s savings $%g, spend $%g, tokens %d, want $0.06, $0.02 and 6", path, tr.TotalSavings, tr.TotalCost, tr.TotalTokens)
		}
	}
	q := NewListTracesQuery("ours", now.Add(-time.Second), now.Add(time.Second), "", "", "", "", "", "")
	r, err := NewListTracesHandler(conn).Handle(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	traces := r.([]query.TraceReadModel)
	if len(traces) != 1 {
		t.Fatalf("got %d traces", len(traces))
	}
	check("list", traces[0])
	one, err := NewGetTraceHandler(conn).Handle(ctx, NewGetTraceQuery("trace", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	check("detail", one.(query.TraceReadModel))
}
