package traces

import (
	"math"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/telemetry/modelusage"
)

func TestStoredPriceEvidenceClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := t.Context()
	for name, tc := range map[string]struct {
		a     map[string]string
		usd   float64
		known bool
	}{
		"json":     {map[string]string{"llm.cost_details": `{"total":0.017,"currency":"USD"}`}, .017, true},
		"zero":     {map[string]string{"llm.cost_details": `{"total":0}`, "cost_usd": "1"}, 0, true},
		"missing":  {map[string]string{"llm.cost_details": `{"input":1}`}, 0, false},
		"unpriced": {map[string]string{"llm.cost_details": `{"total":0}`, "cost.unpriced": "true"}, 0, false},
		"null":     {map[string]string{"llm.cost_details": `{"total":null}`}, 0, false},
		"string":   {map[string]string{"llm.cost_details": `{"total":"1"}`}, 0, false},
		"invalid":  {map[string]string{"llm.cost_details": `{"total":-1}`, "cost_usd": "0.004"}, .004, true},
		"explicit": {map[string]string{"llm.cost.total": "0", "llm.cost_details": `{"total":1}`}, 0, true},
		"spaced":   {map[string]string{"cost_usd": " 0.0200 ", "cost.estimated_usd": "1"}, .02, true},
	} {
		var got *float64
		if err := conn.QueryRow(ctx, "SELECT "+nullablePriceSQL("attrs", costAttrs)+" FROM (SELECT ? AS attrs)", tc.a).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if (got != nil) != tc.known || got != nil && *got != tc.usd {
			var amount float64
			if got != nil {
				amount = *got
			}
			t.Errorf("%s: SQL got %g, known=%v, want %g, known=%v", name, amount, got != nil, tc.usd, tc.known)
		}
		g := modelusage.Attribute([]modelusage.Span{{ID: "one", Name: "provider.test", Attrs: tc.a}})
		if (g.Priced > 0) != tc.known || g.USD != tc.usd {
			t.Errorf("%s: trace got %g, priced=%d, want %g, known=%v", name, g.USD, g.Priced, tc.usd, tc.known)
		}
	}
}

func TestStoredTokenPartitionsMatchTraceDetailClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	cases := map[string]map[string]string{
		"decimals":         {"llm.tokens.input": "42.0", "llm.tokens.output": "11.0", "llm.tokens.cache_read": "5.0", "llm.tokens.reasoning": "2.0"},
		"cache-only":       {"cache_read_tokens": "8", "cache_creation_tokens": "9"},
		"explicit-zero":    {"llm.tokens.input": "10", "llm.tokens.output": "0", "gen_ai.usage.output_tokens": "100"},
		"cache-total":      {"llm.tokens.input": "12", "llm.tokens.cached": "8", "llm.tokens.cache_creation": "0", "cache_creation_tokens": "8"},
		"aggregate-write":  {"llm.tokens.input": "12", "llm.tokens.cached": "8", "llm.tokens.cache_creation": "3"},
		"blank-alias":      {"llm.tokens.input": " ", "gen_ai.usage.input_tokens": "9", "gen_ai.usage.output_tokens": " 1 "},
		"non-finite":       {"llm.tokens.input": "NaN", "llm.tokens.output": "3"},
		"invalid-negative": {"llm.tokens.input": "-3", "llm.tokens.output": "1"},
		"invalid-fraction": {"llm.tokens.input": "3.5", "llm.tokens.output": "1"},
		"invalid-cache":    {"llm.tokens.input": "3", "llm.tokens.cache_read": "4"},
		"invalid-hour":     {"llm.tokens.input": "10", "llm.tokens.cache_write": "2", "llm.tokens.cache_write_1h": "3"},
		"invalid-large":    {"llm.tokens.input": "2147483648"},
	}
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces
		(Timestamp, TraceId, SpanId, SpanName, SpanAttributes)`)
	if err != nil {
		t.Fatal(err)
	}
	for id, a := range cases {
		a["tenant.id"] = "a"
		if err := batch.Append(now, id, "single", "provider.test", a); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	samples, args := requestSamplesSQL(metricsWindow{TenantID: "a", Start: now.Add(-time.Second), End: now.Add(time.Second)})
	rows, err := conn.Query(ctx, "SELECT TraceId,input_tokens,output_tokens,cached_tokens,reasoning_tokens FROM ("+samples+")", args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var got [4]float64
		if err := rows.Scan(&id, &got[0], &got[1], &got[2], &got[3]); err != nil {
			t.Fatal(err)
		}
		u := modelusage.Attribute([]modelusage.Span{{ID: "single", Name: "provider.test", Attrs: cases[id]}})
		want := [4]float64{float64(u.Input), float64(u.Output), float64(u.Cached), float64(u.Reasoning)}
		if got != want {
			t.Errorf("%s: dashboard %v, detail %v", id, got, want)
		}
		delete(cases, id)
	}
	if rows.Err() != nil || len(cases) != 0 {
		t.Fatalf("incomplete rows: %v (%d missing)", rows.Err(), len(cases))
	}
}

func TestUnsplitTotalsStayInUsageWithoutInventingAPrice(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := tenantCtx("a")
	now := time.Now().UTC().Truncate(time.Second)
	start, end := now.Add(-time.Second), now.Add(time.Second)
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces
		(Timestamp, TraceId, SpanId, SpanName, SpanAttributes)`)
	if err != nil {
		t.Fatal(err)
	}
	for id, a := range map[string]map[string]string{
		"known":   {"llm.tokens.input": "5", "llm.tokens.output": "7", "cost_usd": "0.01"},
		"unsplit": {"gen_ai.usage.total_tokens": "45"},
	} {
		a["tenant.id"], a["user.id"] = "a", "user"
		if err := batch.Append(now, id, "call", "provider.test", a); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	result, err := NewMetricsDashboardHandler(conn).Handle(ctx, &MetricsDashboardQuery{StartTime: start, EndTime: end})
	if err != nil {
		t.Fatal(err)
	}
	d := result.(MetricsDashboardResult)
	if d.TotalTokens != 57 || d.TotalInputTokens != 5 || d.TotalOutputTokens != 7 || d.TotalCost != .01 {
		t.Errorf("dashboard %d total, %d in, %d out, $%g, want 57 total, 5 in, 7 out and $0.01", d.TotalTokens, d.TotalInputTokens, d.TotalOutputTokens, d.TotalCost)
	}
	result, err = NewListUsersHandler(conn).Handle(ctx, NewListUsersQuery(start, end, "user", "total_tokens", 50, 0))
	if err != nil {
		t.Fatal(err)
	}
	users := result.(UserListResult).Users
	if len(users) != 1 || users[0].TotalTokens != 57 || users[0].TotalCost != .01 {
		t.Errorf("user aggregate: %+v", users)
	}
	samples, args := requestSamplesSQL(metricsWindow{TenantID: "a", Start: start, End: end})
	var avg float64
	if err := conn.QueryRow(ctx, "SELECT "+requestMetrics["tokens_per_request"].Expr+" FROM ("+samples+")", args...).Scan(&avg); err != nil || avg != 28.5 {
		t.Errorf("tokens per request %g, %v, want 28.5", avg, err)
	}
}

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
