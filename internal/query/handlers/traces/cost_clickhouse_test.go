package traces

import (
	"math"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/services/catalog"
	"github.com/everstacklabs/everstack/internal/telemetry/metrics"
)

func TestMixedTracePricingClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := database.WithTenantSchema(t.Context(), "tenant_a")
	err := conn.Exec(ctx, `ALTER TABLE otel_traces
		ADD COLUMN ScopeName String,
		ADD COLUMN SpanKind String,
		ADD COLUMN StatusMessage String,
		ADD COLUMN Events Nested(Timestamp DateTime64(9), Name String, Attributes Map(String, String))`)
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		b, err := os.ReadFile("../../../../cmd/config/gateway/defaults/" + name + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	cache := catalog.NewCache()
	if err := cache.Load(read("models"), read("providers")); err != nil {
		t.Fatal(err)
	}
	metrics.SetGlobalCalculator(metrics.NewCostCalculatorFromCache(cache))
	t.Cleanup(func() { metrics.SetGlobalCalculator(nil) })
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces (Timestamp,TraceId,SpanId,ParentSpanId,SpanName,ServiceName,ResourceAttributes,SpanAttributes,Duration,StatusCode)`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	add := func(trace, id, parent, name string, a map[string]string) {
		if a["tenant.id"] == "" {
			a["tenant.id"] = "tenant_a"
		}
		if err := batch.Append(now, trace, id, parent, name, "gateway", map[string]string{"tenant.id": "tenant_a"}, a, int64(time.Second), "Ok"); err != nil {
			t.Fatal(err)
		}
	}
	add("mixed", "root", "", "gateway.chat", map[string]string{"cost.estimated_usd": "0.02", "llm.tokens.input": "100"})
	add("mixed", "price", "root", "provider.openai.chat", map[string]string{"llm.tokens.input": "100", "cost_usd": "0.02", "cost.estimated_usd": "9"})
	for i := 0; i < 2; i++ {
		add("mixed", "legacy", "root", "gen_ai.chat", map[string]string{"gen_ai.usage.input_tokens": "10000", "gen_ai.usage.cache_read.input_tokens": "9000", "gen_ai.provider.name": "openai", "gen_ai.response.model": "gpt-5.4-mini", "gen_ai.request.model": "gpt-6-astra"})
	}
	add("mixed", "unlisted", "root", "provider.local", map[string]string{"llm.tokens.input": "500", "llm.model": "unknown"})
	add("mixed", "wrapper", "root", "agent.turn.2", map[string]string{"cost_usd": "0.003", "llm.tokens.output": "10"})
	add("mixed", "foreign", "root", "provider.openai.chat", map[string]string{"tenant.id": "tenant_b", "llm.cost.total": "50"})
	add("zero", "z", "", "provider.openai.chat", map[string]string{"llm.tokens.input": "11", "gen_ai.usage.cost": "0", "cost.estimated_usd": "13"})
	add("unknown", "u", "", "provider.unknown", map[string]string{"llm.tokens.input": "45", "llm.model": "unknown"})
	add("mapped", "alias", "", "provider.custom", map[string]string{"cents_as_usd": "0.045", "usr.prompt": "700"})
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	const want = 0.024425
	assertTotal := func(r query.TraceReadModel) {
		t.Helper()
		if math.Abs(r.TotalCost-want) > 1e-10 || r.TotalTokens != 10610 || r.CachedTokens != 9000 || r.PricedSpanCount != 3 || r.UnpricedSpanCount != 1 {
			t.Errorf("got USD %.9f tokens %d cached %d, want %.9f 10610 9000", r.TotalCost, r.TotalTokens, r.CachedTokens, want)
		}
	}
	list := NewListTracesQuery("tenant_a", now.Add(-time.Second), now.Add(time.Second), "", "", "", "", "", "")
	list.ExcludeOperational = true
	list.SemanticMappings = map[string][]string{"cost": {"cents_as_usd"}, "input_tokens": {"usr.prompt"}}
	getList := func() []query.TraceReadModel {
		t.Helper()
		raw, err := NewListTracesHandler(conn).Handle(ctx, list)
		if err != nil {
			t.Fatal(err)
		}
		return raw.([]query.TraceReadModel)
	}
	all := getList()
	if len(all) != 4 {
		t.Fatalf("got %d traces", len(all))
	}
	for _, r := range all {
		switch r.TraceID {
		case "mixed":
			assertTotal(r)
		case "zero", "unknown":
			if r.TotalCost != 0 {
				t.Errorf("trace %q got %.9f", r.TraceID, r.TotalCost)
			}
		case "mapped":
			if r.TotalCost != 0.045 || r.InputTokens != 700 {
				t.Errorf("lost tenant aliases %.9f/%d", r.TotalCost, r.InputTokens)
			}
		}
	}
	one, err := NewGetTraceHandler(conn).Handle(ctx, NewGetTraceQuery("mixed", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	assertTotal(one.(query.TraceReadModel))
	min, max := 0.024, 0.025
	list.MinCost, list.MaxCost = &min, &max
	list.Limit = 1
	if got := getList(); len(got) != 1 || got[0].TraceID != "mixed" {
		t.Fatalf("cost filter missed mixed trace")
	}
	raw, err := NewTraceByIDHandler(conn).Handle(ctx, NewGetTraceByIDQuery("mixed", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	var included, excluded int
	for _, s := range raw.([]query.SpanReadModel) {
		if s.SpanID != "legacy" {
			continue
		}
		if s.SpanAttributes["cost.included"] == "true" && s.SpanAttributes["cost.source"] == "catalog.read" {
			included++
		} else if s.SpanAttributes["cost.included"] == "false" {
			excluded++
		}
	}
	if included != 1 || excluded != 1 {
		t.Fatalf("legacy span replay: %d included %d excluded", included, excluded)
	}
	zero := 0.0
	list.MinCost, list.MaxCost = nil, &zero
	if got := getList(); len(got) != 1 || got[0].TraceID != "zero" || got[0].PricedSpanCount != 1 {
		t.Fatalf("zero price and missing cost conflated")
	}
	tree, err := NewTraceTreeHandler(conn).Handle(ctx, NewGetTraceTreeQuery("mixed", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	if tree.(*query.SpanTreeNode).Span.SpanAttributes["cost.included"] != "false" {
		t.Error("wrapped price counted in tree")
	}
	var legacyChildren int
	for _, node := range tree.(*query.SpanTreeNode).Children {
		if node.Span.SpanID == "legacy" {
			legacyChildren++
			if node.Span.SpanAttributes["cost.included"] != "true" || node.Span.SpanAttributes["usage.included"] != "true" {
				t.Error("tree kept discarded replay of priced call")
			}
		}
	}
	if legacyChildren != 1 {
		t.Errorf("want one legacy generation in tree, got %d", legacyChildren)
	}
	var original uint64
	if err := conn.QueryRow(ctx, `SELECT count() FROM otel_traces WHERE SpanId='legacy' AND mapContains(SpanAttributes,'cost.estimated_usd')`).Scan(&original); err != nil || original != 0 {
		t.Fatalf("stored data was changed count=%d err=%v", original, err)
	}
}

func TestDashboardStoredCostsClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces (Timestamp,TraceId,SpanId,ParentSpanId,SpanName,ServiceName,ResourceAttributes,SpanAttributes,Duration,StatusCode)`)
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, parent, name string, attrs map[string]string) {
		attrs["tenant.id"] = "a"
		if err := batch.Append(now, "t", id, parent, name, "gateway", map[string]string{}, attrs, int64(time.Second), "Ok"); err != nil {
			t.Fatal(err)
		}
	}
	add("root", "", "gateway.chat", map[string]string{"cost.estimated_usd": "0.02", "llm.tokens.input": "100"})
	add("other", "root", "agent.turn.b", map[string]string{"cost_usd": "0.003", "llm.tokens.input": "65"})
	add("middle", "root", "router", map[string]string{})
	add("processing", "root", "gateway.response.process", map[string]string{"llm.response.model": "gpt-4o", "llm.tokens.input": "100", "cost.estimated_usd": "0.02"})
	for i := 0; i < 2; i++ {
		add("a", "middle", "provider.openai.chat", map[string]string{"llm.tokens.input": "100", "llm.tokens.cached": "90", "llm.tokens.cache_write": "15", "cost_usd": "0.02", "cost.estimated_usd": "9"})
	}
	add("b", "root", "provider.unknown", map[string]string{"llm.tokens.input": "10", "gen_ai.usage.cost": "0", "cost.estimated_usd": "13"})
	add("c", "root", "claude_code.llm_request", map[string]string{"input_tokens": "5", "cache_read_tokens": "40", "cache_creation_tokens": "5", "cost_usd": "0.02"})
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	samples, args := requestSamplesSQL(metricsWindow{TenantID: "a", Start: now.Add(-time.Second), End: now.Add(time.Second)})
	var usd, input, read float64
	if err := conn.QueryRow(ctx, "SELECT cost,input_tokens,cached_tokens FROM ("+samples+")", args...).Scan(&usd, &input, &read); err != nil {
		t.Fatal(err)
	}
	if math.Abs(usd-.043) > 1e-10 || input != 225 || read != 115 {
		t.Errorf("got %g USD, %g input, %g reads; want 0.043 USD, 225 input, 115 reads", usd, input, read)
	}
}
