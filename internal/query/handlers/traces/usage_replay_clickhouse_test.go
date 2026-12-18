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
		"actual":           {map[string]string{"cost.actual_usd": "0.012", "cost.estimated_usd": "1"}, .012, true},
		"free-actual":      {map[string]string{"cost.actual_usd": "0", "cost.estimated_usd": "1"}, 0, true},
		"foreign":          {map[string]string{"llm.cost.total": "99", "llm.cost.currency": "EUR"}, 0, false},
		"numeric-currency": {map[string]string{"llm.cost_details": `{"total":99,"currency":978}`}, 0, false},
		"foreign-json":     {map[string]string{"llm.cost_details": `{"total":99,"currency":"CAD"}`, "cost_usd": "0.15"}, .15, true},
		"usd":              {map[string]string{"llm.cost.total": "0.129", "llm.cost.currency": " usd "}, .129, true},
		"json":             {map[string]string{"llm.cost_details": `{"total":0.017,"currency":"USD"}`}, .017, true},
		"zero":             {map[string]string{"llm.cost_details": `{"total":0}`, "cost_usd": "1"}, 0, true},
		"missing":          {map[string]string{"llm.cost_details": `{"input":1}`}, 0, false},
		"unpriced":         {map[string]string{"llm.cost_details": `{"total":0}`, "cost.unpriced": "true"}, 0, false},
		"null":             {map[string]string{"llm.cost_details": `{"total":null}`}, 0, false},
		"string":           {map[string]string{"llm.cost_details": `{"total":"1"}`}, 0, false},
		"invalid":          {map[string]string{"llm.cost_details": `{"total":-1}`, "cost_usd": "0.004"}, .004, true},
		"explicit":         {map[string]string{"llm.cost.total": "0", "llm.cost_details": `{"total":1}`}, 0, true},
		"spaced":           {map[string]string{"cost_usd": " 0.0200 ", "cost.estimated_usd": "1"}, .02, true},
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
		"reasoning-alias":  {"llm.usage.completion_tokens": "12", "llm.token_count.reasoning": "3"},
		"reasoning-subset": {"llm.tokens.input": "1", "llm.tokens.output": "2", "reasoning_tokens": "20"},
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

func TestStoredCostCoverageClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces
		(Timestamp, TraceId, SpanId, ParentSpanId, SpanName, SpanAttributes)`)
	if err != nil {
		t.Fatal(err)
	}
	turn := modelusage.Span{ID: "root", Name: "agent.turn.1", Attrs: map[string]string{"cost.unpriced": "true", "cost.known_subtotal_usd": ".03", "llm.tokens.input": "12"}}
	known := modelusage.Span{ID: "k", Parent: "root", Name: "provider.a", Attrs: map[string]string{"cost_usd": ".03"}}
	missing := modelusage.Span{ID: "m", Parent: "root", Name: "provider.b", Attrs: map[string]string{"cost.unpriced": "true"}}
	root := modelusage.Span{ID: "root", Name: "gateway.chat", Attrs: map[string]string{"cost_usd": ".25"}}
	token := modelusage.Span{ID: "root", Name: "gen_ai.chat", Attrs: map[string]string{"llm.tokens.input": "12"}}
	free := modelusage.Span{ID: "zero", Parent: "root", Name: "provider.b", Attrs: map[string]string{"cost_usd": "0"}}
	cases := map[string][]modelusage.Span{
		"known": {known}, "unpriced": {missing}, "partial": {turn}, "partial-known": {turn, known},
		"partial-missing": {turn, missing}, "partial-both": {turn, known, missing},
		"split": {token, known}, "missing-covered": {root, missing}, "replay": {root, known, missing, known, missing},
		"zero": {free}, "zero-and-missing": {root, free, missing}, "inferred": {token},
		"ordinary": {{ID: "non-model", Name: "tool.run", Attrs: map[string]string{"input_tokens": "1"}}},
		"model":    {{ID: "legacy", Name: "execute", Attrs: map[string]string{"model": "unknown-model", "input_tokens": "1"}}},
	}
	for id, calls := range cases {
		for _, s := range calls {
			s.Attrs["tenant.id"] = "a"
			if err := batch.Append(now, id, s.ID, s.Parent, s.Name, s.Attrs); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	sql, args := requestSamplesSQL(metricsWindow{TenantID: "a", Start: now.Add(-time.Second), End: now.Add(time.Second)})
	rows, err := conn.Query(ctx, "SELECT TraceId,cost,toUInt64(priced_spans),toUInt64(unpriced_spans),reported_tokens FROM ("+sql+")", args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var usd, tokens float64
		var priced, unpriced uint64
		if err := rows.Scan(&id, &usd, &priced, &unpriced, &tokens); err != nil {
			t.Fatal(err)
		}
		want := modelusage.Attribute(cases[id])
		if usd != want.USD || priced != uint64(want.Priced) || unpriced != uint64(want.Unpriced) || tokens != float64(want.Tokens) {
			t.Errorf("%q: dashboard %g USD, %d priced, %d unpriced, %g tokens, trace %+v", id, usd, priced, unpriced, tokens, want)
		}
		delete(cases, id)
	}
	if rows.Err() != nil || len(cases) != 0 {
		t.Fatalf("rows error %v, %d missing", rows.Err(), len(cases))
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
		a["tenant.id"], a["user.id"], a["session.id"] = "a", "user", "session"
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
	if d.PricedSpanCount != 1 || d.UnpricedSpanCount != 1 {
		t.Errorf("dashboard got %d priced, %d unpriced", d.PricedSpanCount, d.UnpricedSpanCount)
	}
	if d.TotalTokens != 57 || d.TotalInputTokens != 5 || d.TotalOutputTokens != 7 || d.TotalCost != .01 {
		t.Errorf("dashboard %d total, %d in, %d out, $%g, want 57 total, 5 in, 7 out and $0.01", d.TotalTokens, d.TotalInputTokens, d.TotalOutputTokens, d.TotalCost)
	}
	result, err = NewListUsersHandler(conn).Handle(ctx, NewListUsersQuery(start, end, "user", "total_tokens", 50, 0))
	if err != nil {
		t.Fatal(err)
	}
	users := result.(UserListResult).Users
	if len(users) != 1 || users[0].TotalTokens != 57 || users[0].TotalCost != .01 || users[0].PricedSpanCount != 1 || users[0].UnpricedSpanCount != 1 {
		t.Errorf("user aggregate: %+v", users)
	}
	result, err = NewListSessionsHandler(conn).Handle(ctx, NewListSessionsQuery(start, end, "user", "", "total_cost", 50, 0))
	if err != nil {
		t.Fatal(err)
	}
	sessions := result.(SessionListResult).Sessions
	if len(sessions) != 1 || sessions[0].TotalTokens != 57 || sessions[0].TotalCost != .01 || sessions[0].PricedSpanCount != 1 || sessions[0].UnpricedSpanCount != 1 {
		t.Errorf("session aggregate: %+v", sessions)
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

// Copies need not be adjacent or arrive in producer order. A missing
// measurement on one copy must not suppress evidence on another.
func TestReplayPrefersCompleteEvidenceClickHouse(t *testing.T) {
	c := liveIdentityTestConn(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	b, err := c.PrepareBatch(ctx, "INSERT INTO otel_traces (Timestamp,TraceId,SpanId,SpanName,SpanAttributes)")
	if err != nil {
		t.Fatal(err)
	}
	for _, reverse := range []bool{false, true} {
		for id, partial := range map[string]map[string]string{
			"subtotal": {"llm.tokens.input": "10", "llm.tokens.output": "2", "cost.unpriced": "true", "cost.known_subtotal_usd": ".03"},
			"total":    {"llm.tokens.input": "10", "llm.tokens.output": "2"},
			"invalid":  {"llm.tokens.input": "10", "llm.tokens.output": "2"},
		} {
			p := map[string]string{"cost_usd": ".05"}
			switch id {
			case "total":
				p["llm.tokens.total"] = "12"
			case "invalid":
				p["llm.tokens.input"] = "-1"
			}
			if reverse {
				id += "-reverse"
				p, partial = partial, p
			}
			var spans []modelusage.Span
			for _, a := range []map[string]string{partial, p} {
				a["tenant.id"] = "a"
				if err := b.Append(now, id, "one", "provider.a", a); err != nil {
					t.Fatal(err)
				}
				spans = append(spans, modelusage.Span{ID: "one", Name: "provider.a", Attrs: a})
			}
			for i := 0; i < 2; i++ {
				u := modelusage.Attribute(spans)
				if u.USD != .05 || u.Priced != 1 || u.Unpriced != 0 || u.Input != 10 || u.Output != 2 || u.Tokens != 12 {
					t.Errorf("detail %s pass %d %+v", id, i, u)
				}
			}
		}
	}
	if err := b.Send(); err != nil {
		t.Fatal(err)
	}
	start, end := now.Add(-time.Second), now.Add(time.Second)
	whole, args := requestSamplesSQL(metricsWindow{TenantID: "a", Start: start, End: end})
	var failures []string
	err = c.QueryRow(ctx, `SELECT groupArray(TraceId) FROM (`+whole+`)
		WHERE cost!=0.05 OR priced_spans!=1 OR unpriced_spans>0 OR input_tokens!=10 OR output_tokens!=2 OR reported_tokens!=12`, args...).Scan(&failures)
	if err != nil || len(failures) > 0 {
		t.Errorf("dashboard failures %v, error %v", failures, err)
	}
	sql, args := (UsageWindow{Tenant: "a", Start: start, End: end}).TokensSQL()
	var n uint64
	err = c.QueryRow(ctx, "SELECT countIf(input_tokens=10 AND output_tokens=2 AND reported_tokens=12) FROM ("+sql+")", args...).Scan(&n)
	if err != nil || n != 6 {
		t.Errorf("alert matched %d/6, error %v", n, err)
	}
}
