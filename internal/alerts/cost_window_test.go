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
		got, err := e.queryCostAt(ctx, r, end)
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
		got, err := e.queryCostAt(ctx, r, now)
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
	if _, err := e.queryCostAt(ctx, r, now); !errors.Is(err, errNoData) {
		t.Fatalf("incomplete window cannot resolve a high-cost alert, got %v", err)
	}
	r.Threshold = 8
	if got, err := e.queryCostAt(ctx, r, now); err != nil || got != 9 {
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
