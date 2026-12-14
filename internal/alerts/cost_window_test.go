package alerts

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/telemetry/tracestest"
)

func TestCostAlertCountsNestedGenerationsAtTheirLeaves(t *testing.T) {
	conn := tracestest.Open(t)
	ctx := t.Context()
	end := time.Now().UTC().Truncate(time.Second)
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces
		(Timestamp,TraceId,SpanId,ParentSpanId,SpanName,SpanAttributes)`)
	if err != nil {
		t.Fatal(err)
	}
	add := func(id, parent, name string, a map[string]string) {
		a["tenant.id"] = "nested"
		if err := batch.Append(end.Add(-time.Second), "trace", id, parent, name, a); err != nil {
			t.Fatal(err)
		}
	}
	// An imported SDK reports a generation around its provider. Its price
	// should not survive a filter that excludes the actual provider call.
	add("root", "", "gen_ai.chat", map[string]string{"gen_ai.response.model": "outer", "cost_usd": "0.06"})
	add("bridge", "root", "internal", map[string]string{})
	add("a", "bridge", "provider.a", map[string]string{"gen_ai.response.model": "actual", "cost_usd": "0.06"})
	add("a", "bridge", "provider.a", map[string]string{"gen_ai.response.model": "actual", "cost_usd": "0.06"})
	add("b", "root", "provider.b", map[string]string{"gen_ai.response.model": "retry", "cost_usd": "0.02"})
	// A parent with tokens only cannot make a fully priced window incomplete.
	add("parent", "", "gen_ai.chat", map[string]string{"gen_ai.usage.input_tokens": "12"})
	add("c", "parent", "provider.c", map[string]string{"gen_ai.response.model": "actual", "cost_usd": "0"})
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	e := NewEvaluator(nil, conn, nil)
	for filters, want := range map[string]float64{"": .08, `{"model":"actual"}`: .06, `{"model":"outer"}`: 0, `{"model":"retry"}`: .02} {
		r := &AlertRuleRecord{TenantID: "nested", Metric: "total_cost", DurationSeconds: 300, Operator: ">", Threshold: 1, Filters: []byte(filters)}
		got, err := e.queryUsageAt(ctx, r, end)
		if err != nil || math.Abs(got-want) > 1e-10 {
			t.Errorf("filter %q got %g, %v, want %g", filters, got, err, want)
		}
	}
}

func TestRollingCostAlertsClickHouse(t *testing.T) {
	conn := tracestest.Open(t)
	ctx := t.Context()
	now := time.Date(2020, 12, 1, 11, 2, 0, 100, time.UTC)
	if err := conn.Exec(ctx, `CREATE TABLE trace_metrics_hourly(period DateTime,tenant_id String,total_cost Float64,request_count UInt64,model String,provider String,environment String) ENGINE=Memory`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(ctx, `INSERT INTO trace_metrics_hourly VALUES(?, 'test', 100,1,'m','openai','prod')`, now.Truncate(time.Hour)); err != nil {
		t.Fatal(err)
	}
	batch, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces (Timestamp,TraceId,SpanId,ParentSpanId,SpanName,ServiceName,ResourceAttributes,SpanAttributes,Duration,StatusCode)`)
	if err != nil {
		t.Fatal(err)
	}
	add := func(at time.Time, tenant, id, span, name, model, provider, usd string) {
		a := map[string]string{"llm.response.model": model, "gen_ai.provider.name": provider, "cost.estimated_usd": "50", "cost_usd": usd}
		if tenant != "" {
			a["tenant.id"] = tenant
		}
		if err := batch.Append(at, id, span, "", name, "gateway", map[string]string{"tenant.id": "test", "deployment.environment": "prod"}, a, int64(100), "Ok"); err != nil {
			t.Fatal(err)
		}
	}
	add(now.Add(-time.Minute), "test", "a", "gw", "gateway.chat.completion", "m", "openai", "2")
	for i := 0; i < 2; i++ {
		add(now.Add(-time.Minute), "test", "a", "p", "provider.openai", "m", "openai", "2")
	}
	add(now.Add(-time.Minute), "test", "a", "retry", "provider.openai", "m", "openai", "1")
	add(now.Add(-time.Minute), "other", "a", "foreign", "provider.openai", "m", "openai", "71")
	add(now.Add(-2*time.Minute), "", "b", "p", "gen_ai.chat", "m2", "anthropic", "4")
	add(now.Add(-5*time.Minute-time.Second), "test", "expired", "c", "provider.openai", "m", "openai", "25")
	add(now.Add(time.Second*30), "test", "future", "d", "provider.openai", "m", "openai", "25")
	add(now.Add(-5*time.Minute), "test", "start", "first", "provider.openai", "m", "openai", "1")
	add(now.Add(-5*time.Minute-time.Nanosecond), "test", "prior", "old", "provider.openai", "m", "openai", "100")
	add(now, "test", "end", "boundary", "provider.openai", "m", "openai", "200")
	add(now.Add(-time.Nanosecond), "test", "a", "last", "provider.openai", "m", "openai", "1")
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
	e := NewEvaluator(nil, conn, nil)
	check := func(metric, filters string, want float64) {
		t.Helper()
		r := &AlertRuleRecord{Metric: metric, TenantID: "test", DurationSeconds: 300, Filters: []byte(filters)}
		got, err := e.queryUsageAt(ctx, r, now)
		if err != nil || math.Abs(got-want) > 1e-10 {
			t.Errorf("%s %s: got %g, %v; want %g", metric, filters, got, err, want)
		}
	}
	check("hourly_cost", "", 9)
	check("total_cost", "", 9)
	check("avg_cost_per_request", "", 3)
	check("hourly_cost", `{"model":"m","provider":"openai","environment":"prod"}`, 5)
	check("hourly_cost", `{"model":"m","provider":"openai","environment":"staging"}`, 0)

	if err := conn.Exec(ctx, `INSERT INTO otel_traces (Timestamp,TraceId,SpanId,SpanName,SpanAttributes) VALUES (fromUnixTimestamp64Nano(?),'no-price','u','provider.unknown',map('tenant.id','test','llm.tokens.input','1'))`, now.Add(-time.Second).UnixNano()); err != nil {
		t.Fatal(err)
	}
	r := &AlertRuleRecord{TenantID: "test", Metric: "hourly_cost", DurationSeconds: 300, Operator: ">", Threshold: 10}
	if _, err := e.queryUsageAt(ctx, r, now); !errors.Is(err, errNoData) {
		t.Fatalf("incomplete window cannot resolve a high-cost alert, got %v", err)
	}
	r.Threshold = 8
	if got, err := e.queryUsageAt(ctx, r, now); err != nil || got != 9 {
		t.Fatalf("known subtotal already breached: %g %v", got, err)
	}
	// Exercise the production dispatch too. The historical samples are
	// outside the live window but the hourly row would have reported 100.
	if err := conn.Exec(ctx, `INSERT INTO trace_metrics_hourly VALUES(?, 'test', 100,1,'m','openai','prod')`, time.Now().UTC().Truncate(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, err := e.queryMetric(ctx, r); err != nil || got != 0 {
		t.Fatalf("stale data leaked into live window: %g %v", got, err)
	}
}

func TestCacheAndTokenAlertsFollowCallsClickHouse(t *testing.T) {
	conn := tracestest.Open(t)
	ctx := t.Context()
	now := time.Date(2020, 12, 1, 10, 3, 0, 75, time.UTC)
	if err := conn.Exec(ctx, `CREATE TABLE trace_metrics_hourly(period DateTime,tenant_id String,total_input_tokens UInt64,total_output_tokens UInt64) ENGINE=Memory`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(ctx, `INSERT INTO trace_metrics_hourly VALUES(?, 'usage', 10000,7)`, time.Now().UTC().Truncate(time.Hour)); err != nil {
		t.Fatal(err)
	}
	b, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces (Timestamp,TraceId,SpanId,ParentSpanId,SpanName,ResourceAttributes,SpanAttributes)`)
	if err != nil {
		t.Fatal(err)
	}
	add := func(at time.Time, trace, id, parent, name string, a map[string]string) {
		if err := b.Append(at, trace, id, parent, name, map[string]string{"tenant.id": "usage", "deployment.environment": "prod"}, a); err != nil {
			t.Fatal(err)
		}
	}
	at := now.Add(-10 * time.Second)
	add(at, "one", "root", "", "workflow.run", map[string]string{"llm.tokens.total": "22", "cost.savings_usd": "0.06", "model.served": "outer"})
	add(at, "one", "bridge", "root", "gateway.response.process", map[string]string{"llm.tokens.total": "386", "cost.savings_usd": "900"})
	for i := 0; i < 2; i++ {
		add(at, "one", "a", "bridge", "gateway.chat.completion", map[string]string{"llm.tokens.total": "12", "model.served": "a", "provider": "p", "cost.savings_usd": "0.03"})
	}
	add(at, "one", "p", "a", "provider.p", map[string]string{"gen_ai.usage.input_tokens": "4", "gen_ai.usage.output_tokens": "8", "gen_ai.response.model": "a", "provider": "p"})
	add(at, "one", "b", "root", "agent.turn.1", map[string]string{"input_tokens": "4", "cache_read_tokens": "6", "model.served": "b", "cost.savings_usd": "0.03"})
	add(now.Add(-5*time.Minute), "two", "start", "", "provider.c", map[string]string{"llm.tokens.input": "6", "cost.savings_usd": " 0.01 "})
	add(now.Add(-5*time.Minute-time.Nanosecond), "early", "p", "", "provider.c", map[string]string{"llm.tokens.input": "200", "cost.savings_usd": "1"})
	add(now.Add(-time.Nanosecond), "two", "last", "", "provider.c", map[string]string{"llm.tokens.output": "2"})
	add(now, "end", "p", "", "provider.c", map[string]string{"llm.tokens.input": "300", "cost.savings_usd": "2"})
	add(at, "one", "foreign", "root", "gateway.chat.completion", map[string]string{"tenant.id": "another", "llm.tokens.total": "300", "cost.savings_usd": "2"})
	// Keep the production dispatch independent of the fixed historical window.
	live := time.Now().UTC().Add(-10 * time.Second)
	add(live, "live", "root", "", "workflow.run", map[string]string{"llm.tokens.total": "324", "cost.savings_usd": "2.06"})
	add(live, "live", "hit", "root", "gateway.chat.completion", map[string]string{"llm.tokens.input": "24", "cost.savings_usd": "0.06"})
	add(live, "live", "another", "root", "agent.turn.1", map[string]string{"input_tokens": "300", "cost.savings_usd": "2"})
	add(at, "sparse", "x", "", "agent.turn.1", map[string]string{"tenant.id": "partial", "llm.tokens.total": "30", "cost.unpriced_cached_calls": "1", "cost.savings_usd": "0.005"})
	if err := b.Send(); err != nil {
		t.Fatal(err)
	}
	e := NewEvaluator(nil, conn, nil)
	for _, tc := range []struct {
		metric, filters string
		want            float64
	}{
		{"cost_savings", "", .07}, {"total_tokens", "", 30}, {"token_count", "", 30}, {"input_tokens", "", 20}, {"output_tokens", "", 10}, {"avg_tokens_per_request", "", 15},
		{"total_tokens", `{"model":"a","provider":"p","environment":"prod"}`, 12}, {"total_tokens", `{"model":"outer"}`, 0},
		{"cost_savings", `{"model":"a"}`, .03}, {"cost_savings", `{"model":"b"}`, .03}, {"cost_savings", `{"model":"outer"}`, 0},
	} {
		r := &AlertRuleRecord{TenantID: "usage", Metric: tc.metric, Filters: []byte(tc.filters), DurationSeconds: 300}
		if got, err := e.queryUsageAt(ctx, r, now); err != nil || !(math.Abs(got-tc.want) < 1e-9) {
			t.Errorf("%s %s got %g, %.125v want %g", tc.metric, tc.filters, got, err, tc.want)
		}
	}
	for _, m := range []string{"input_tokens", "output_tokens", "cost_savings"} {
		r := &AlertRuleRecord{TenantID: "partial", Metric: m, DurationSeconds: 300, Operator: "<", Threshold: 100}
		if _, err := e.queryUsageAt(ctx, r, now); !errors.Is(err, errNoData) {
			t.Errorf("%s: partial usage could trigger a low alert, %.100v", m, err)
		}
	}
	for m, want := range map[string]float64{"total_tokens": 30, "cost_savings": .005} {
		r := &AlertRuleRecord{TenantID: "partial", Metric: m, DurationSeconds: 300, Operator: ">", Threshold: .001}
		if got, err := e.queryUsageAt(ctx, r, now); err != nil || got != want {
			t.Errorf("%s partial usage got %g, %.100v want %g", m, got, err, want)
		}
	}
	r := &AlertRuleRecord{TenantID: "usage", Metric: "total_tokens", DurationSeconds: 120}
	if got, err := e.queryMetric(ctx, r); err != nil || got != 324 {
		t.Errorf("live duration got %g, %.100v want 324", got, err)
	}
	r.Metric = "cost_savings"
	if got, err := e.queryMetric(ctx, r); err != nil || math.Abs(got-2.06) > 1e-10 {
		t.Errorf("live savings got %g, %.100v want 2.06", got, err)
	}
}

func TestAlertReplayKeepsTheSelectedMeasurementAndItsLabelsTogether(t *testing.T) {
	conn := tracestest.Open(t)
	ctx := t.Context()
	end := time.Now().UTC().Truncate(time.Second)
	b, err := conn.PrepareBatch(ctx, `INSERT INTO otel_traces
		(Timestamp,TraceId,SpanId,SpanName,ResourceAttributes,SpanAttributes)`)
	if err != nil {
		t.Fatal(err)
	}
	add := func(timeAgo time.Duration, tenant, id, label string, a map[string]string) {
		t.Helper()
		a["tenant.id"], a["gen_ai.response.model"], a["provider"] = tenant, label, label
		if err := b.Append(end.Add(-timeAgo), tenant, id, "provider.chat",
			map[string]string{"deployment.environment": label}, a); err != nil {
			t.Fatal(err)
		}
	}
	// A delayed, incomplete copy of one span must not create a second label
	// for the original measurement or replace a complete measurement.
	add(2*time.Second, "replay", "one", "served", map[string]string{
		"cost_usd": ".05", "llm.tokens.input": "8", "llm.tokens.output": "2", "cost.savings_usd": ".04",
	})
	add(time.Second, "replay", "one", "stale", map[string]string{
		"cost.unpriced": "true", "cost.known_subtotal_usd": ".03", "llm.tokens.total": "10",
		"cost.savings_usd": ".01", "cost.unpriced_cached_calls": "1",
	})
	// Only nonempty IDs establish a replay. Two anonymous calls stay distinct.
	for _, cost := range []string{".02", ".04"} {
		add(time.Second, "anonymous", "", "model", map[string]string{"cost_usd": cost, "llm.tokens.input": "3"})
	}
	add(time.Second, "partial", "one", "model", map[string]string{
		"cost.unpriced": "true", "cost.known_subtotal_usd": ".03",
	})
	if err := b.Send(); err != nil {
		t.Fatal(err)
	}
	e := NewEvaluator(nil, conn, nil)
	check := func(tenant, metric, filter string, want float64) {
		t.Helper()
		r := &AlertRuleRecord{TenantID: tenant, Metric: metric, DurationSeconds: 300, Operator: ">", Threshold: 1, Filters: []byte(filter)}
		got, err := e.queryUsageAt(ctx, r, end)
		if err != nil || math.Abs(got-want) > 1e-9 {
			t.Errorf("%s %s %s = %g, %v, want %g", tenant, metric, filter, got, err, want)
		}
	}
	for metric, want := range map[string]float64{"total_cost": .05, "cost_savings": .04, "total_tokens": 10} {
		check("replay", metric, `{"model":"served","provider":"served","environment":"served"}`, want)
		check("replay", metric, `{"model":"stale"}`, 0)
	}
	check("anonymous", "total_cost", "", .06)
	check("anonymous", "total_tokens", "", 6)
	// A lower bound can prove a breach, but never that the cost is low.
	r := &AlertRuleRecord{TenantID: "partial", Metric: "total_cost", DurationSeconds: 300, Operator: ">", Threshold: .02}
	if got, err := e.queryUsageAt(ctx, r, end); err != nil || math.Abs(got-.03) > 1e-9 {
		t.Errorf("known subtotal = %g, %v, want .03", got, err)
	}
	r.Threshold = 1
	if _, err := e.queryUsageAt(ctx, r, end); !errors.Is(err, errNoData) {
		t.Errorf("partial subtotal must not clear an alert, got %v", err)
	}
}

func TestCostAlertCountsDeepCallsAcrossClickHouseBlocks(t *testing.T) {
	conn := tracestest.Open(t)
	ctx := t.Context()
	end := time.Now().UTC().Truncate(time.Second)
	// Ten thousand traces, each with an imported model span that mirrors
	// its provider's cost through eight unpriced intermediate spans.
	if err := conn.Exec(ctx, `INSERT INTO otel_traces
		(Timestamp,TraceId,SpanId,ParentSpanId,SpanName,SpanAttributes)
		SELECT fromUnixTimestamp64Nano(?), toString(intDiv(number,10)), toString(number),
			if(number%10=0,'',toString(number-1)),
			multiIf(number%10=0,'gen_ai.chat',number%10=9,'provider.p.chat','router'),
			if(number%10 IN (0,9),
				map('tenant.id','deep','gen_ai.response.model','served','cost_usd','0.0032','llm.tokens.input','40'),
				map('tenant.id','deep'))
		FROM numbers(100000)`, end.Add(-time.Second).UnixNano()); err != nil {
		t.Fatal(err)
	}
	e := NewEvaluator(nil, conn, nil)
	for filter, want := range map[string]float64{"": 32, `{"model":"served"}`: 32, `{"model":"other"}`: 0} {
		r := &AlertRuleRecord{TenantID: "deep", Metric: "total_cost", DurationSeconds: 300, Filters: []byte(filter)}
		got, err := e.queryUsageAt(ctx, r, end)
		if err != nil || math.Abs(got-want) > 1e-8 {
			t.Errorf("filter %q got %g, %v, want %g", filter, got, err, want)
		}
	}
}
