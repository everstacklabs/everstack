package traces

import (
	"context"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/google/uuid"
)

// TestMetricsEngine_ClickHouse runs the real statements against ClickHouse:
//
//	EVS_TRACES_TEST_CLICKHOUSE_DSN=clickhouse://default:@127.0.0.1:9000/default \
//	  go test -run ClickHouse ./internal/query/handlers/traces/
//
// It creates (and drops) its own database with the otel_traces columns the
// engine reads, seeds one trace of every shape the Metrics page has to count,
// and asserts the numbers the page shows.
func TestMetricsEngine_ClickHouse(t *testing.T) {
	dsn := os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("EVS_TRACES_TEST_CLICKHOUSE_DSN not set")
	}
	ctx := context.Background()
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	db := "metricsengine_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+db) })
	if err := admin.Exec(ctx, `CREATE TABLE `+db+`.otel_traces (
		Timestamp DateTime64(9),
		TraceId String,
		SpanId String,
		ParentSpanId String,
		SpanName LowCardinality(String),
		ServiceName LowCardinality(String),
		ResourceAttributes Map(LowCardinality(String), String),
		SpanAttributes Map(LowCardinality(String), String),
		Duration Int64,
		StatusCode LowCardinality(String)
	) ENGINE = MergeTree ORDER BY (ServiceName, Timestamp)`); err != nil {
		t.Fatal(err)
	}
	opts.Auth.Database = db
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	seedMetricsFixture(t, conn, t0)

	tctx := tenantCtx("t1")
	start, end := t0, t0.Add(3*time.Hour)

	t.Run("dashboard", func(t *testing.T) {
		res, err := NewMetricsDashboardHandler(conn).Handle(tctx, &MetricsDashboardQuery{StartTime: start, EndTime: end, Compare: true})
		if err != nil {
			t.Fatal(err)
		}
		cmp := res.(MetricsDashboardCompareResult)
		d := cmp.Current

		// Six traces: gateway ok, gateway error, gateway fallback, SDK,
		// workflow, agent. The other tenant, the trace before the window and
		// the trace exactly at the exclusive end are not counted.
		eq(t, "requests", float64(d.TotalRequests), 6)
		// A request is errored when any span in it failed, the Traces list's
		// rule: the failed gateway call, the fallback request (its first
		// provider attempt failed) and the workflow with a failed node.
		eq(t, "errors", float64(d.TotalErrors), 3)
		eq(t, "error rate", d.ErrorRate, 3.0/6)
		// Tokens are counted once per completion even though the gateway
		// wrapper repeats them, and once per agent call even though the turn
		// span repeats them.
		eq(t, "input tokens", float64(d.TotalInputTokens), 100+200+10+30)
		eq(t, "output tokens", float64(d.TotalOutputTokens), 50+400+20+40)
		eq(t, "total tokens", float64(d.TotalTokens), 340+510)
		eq(t, "cached tokens", float64(d.TotalCachedTokens), 60)
		// Cost lives on the gateway wrapper span only.
		eq(t, "cost", d.TotalCost, 0.01)
		eq(t, "unique models", float64(d.UniqueModels), 3)
		eq(t, "unique providers", float64(d.UniqueProviders), 2)
		eq(t, "active users", float64(d.ActiveUsers), 1)
		eq(t, "active sessions", float64(d.ActiveSessions), 1)
		eq(t, "agent turns", float64(d.TotalAgentTurns), 2)
		eq(t, "avg agent turn ms", d.AvgAgentTurnMs, 1500)
		// Request durations: 100, 500, 1000, 2000, 3000, 5000 ms.
		eq(t, "avg latency ms", d.AvgLatencyMs, (100.0+500+1000+2000+3000+5000)/6)
		eq(t, "p50 latency ms", d.P50LatencyMs, 1500)

		// LLM calls: one per generation span, including the failed fallback
		// attempt.
		eq(t, "llm calls", float64(d.TotalLLMCalls), 6)
		eq(t, "llm errors", float64(d.TotalLLMErrors), 2)
		eq(t, "llm error rate", d.LLMErrorRate, 2.0/6)
		eq(t, "ttft samples", float64(d.TtftSamples), 1)
		eq(t, "ttft p50", d.TtftP50Ms, 200)
		eq(t, "output tokens/sec", d.OutputTokensPerSec, 510/(0.8+2.0+0.5+0.9))

		// Previous window holds exactly the one earlier trace.
		eq(t, "previous requests", float64(cmp.Previous.TotalRequests), 1)
		eq(t, "previous input tokens", float64(cmp.Previous.TotalInputTokens), 7)
	})

	t.Run("dashboard filtered by kind", func(t *testing.T) {
		res, err := NewMetricsDashboardHandler(conn).Handle(tctx, &MetricsDashboardQuery{StartTime: start, EndTime: end, Kinds: []string{"gateway"}})
		if err != nil {
			t.Fatal(err)
		}
		d := res.(MetricsDashboardResult)
		// Gateway requests A, B and C only: the agent run and the workflow
		// no longer stretch the latency numbers.
		eq(t, "requests", float64(d.TotalRequests), 3)
		eq(t, "p50 latency ms", d.P50LatencyMs, 1000)
		eq(t, "agent turns", float64(d.TotalAgentTurns), 0)
		// LLM calls made inside those requests: A's, B's and C's two.
		eq(t, "llm calls", float64(d.TotalLLMCalls), 4)
		eq(t, "llm errors", float64(d.TotalLLMErrors), 2)

		res, err = NewMetricsDashboardHandler(conn).Handle(tctx, &MetricsDashboardQuery{StartTime: start, EndTime: end, Kinds: []string{"agent", "llm"}, Providers: []string{"openai"}})
		if err != nil {
			t.Fatal(err)
		}
		d = res.(MetricsDashboardResult)
		eq(t, "agent+llm requests", float64(d.TotalRequests), 2)
		eq(t, "agent+llm llm calls", float64(d.TotalLLMCalls), 2)
	})

	t.Run("dashboard filtered by model", func(t *testing.T) {
		res, err := NewMetricsDashboardHandler(conn).Handle(tctx, &MetricsDashboardQuery{StartTime: start, EndTime: end, Models: []string{"gpt-4o-mini"}})
		if err != nil {
			t.Fatal(err)
		}
		d := res.(MetricsDashboardResult)
		eq(t, "requests", float64(d.TotalRequests), 1)
		eq(t, "llm calls", float64(d.TotalLLMCalls), 1)
		eq(t, "input tokens", float64(d.TotalInputTokens), 10)
	})

	series := func(t *testing.T, q *MetricsTimeSeriesQuery) MetricsTimeSeriesCompareResult {
		t.Helper()
		q.StartTime, q.EndTime = start, end
		if err := q.Validate(); err != nil {
			t.Fatal(err)
		}
		res, err := NewMetricsTimeSeriesHandler(conn).Handle(tctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return res.(MetricsTimeSeriesCompareResult)
	}
	values := func(s MetricsTimeSeriesResult) []float64 {
		out := make([]float64, 0, len(s.Buckets))
		for _, b := range s.Buckets {
			out = append(out, b.Value)
		}
		return out
	}

	t.Run("series sums to the dashboard total", func(t *testing.T) {
		res := series(t, &MetricsTimeSeriesQuery{Metric: "request_count", Granularity: "hour"})
		if len(res.Current) != 1 || res.Current[0].MetricName != "request_count" {
			t.Fatalf("series = %+v, want one named request_count", res.Current)
		}
		eqSlice(t, "requests per hour", values(res.Current[0]), []float64{2, 2, 2})
		if !res.ZeroFilled || res.Granularity != "hour" {
			t.Fatalf("zero_filled=%v granularity=%q, want true/hour", res.ZeroFilled, res.Granularity)
		}
	})

	t.Run("count series is zero-filled, rate series is not", func(t *testing.T) {
		// Cost exists in the first hour only.
		cost := series(t, &MetricsTimeSeriesQuery{Metric: "total_cost", Granularity: "hour"})
		eqSlice(t, "cost per hour", values(cost.Current[0]), []float64{0.01, 0, 0})
		// TTFT was reported in the first hour only: the other hours have no
		// sample and must be absent, not zero.
		ttft := series(t, &MetricsTimeSeriesQuery{Metric: "ttft_p50", Granularity: "hour"})
		if ttft.ZeroFilled || len(ttft.Current) != 1 || len(ttft.Current[0].Buckets) != 1 {
			t.Fatalf("ttft series = %+v, want a single bucket and zero_filled=false", ttft)
		}
		eq(t, "ttft bucket", ttft.Current[0].Buckets[0].Value, 200)
		if !ttft.Current[0].Buckets[0].Timestamp.Equal(t0) {
			t.Fatalf("ttft bucket at %s, want %s", ttft.Current[0].Buckets[0].Timestamp, t0)
		}
	})

	t.Run("minute granularity places samples in their minute", func(t *testing.T) {
		res := series(t, &MetricsTimeSeriesQuery{Metric: "request_count", Granularity: "minute"})
		b := res.Current[0].Buckets
		if len(b) != 180 {
			t.Fatalf("got %d minute buckets, want 180", len(b))
		}
		eq(t, "10:05 bucket", b[5].Value, 1)
		eq(t, "10:06 bucket", b[6].Value, 0)
	})

	t.Run("grouped series are ranked, stable and add up", func(t *testing.T) {
		res := series(t, &MetricsTimeSeriesQuery{Metric: "request_count", GroupBy: "model", Granularity: "hour", Limit: 2})
		names := []string{}
		total := 0.0
		for _, s := range res.Current {
			names = append(names, s.MetricName)
			for _, v := range values(s) {
				total += v
			}
			if len(s.Buckets) != 3 {
				t.Fatalf("series %q has %d buckets, want 3 zero-filled", s.MetricName, len(s.Buckets))
			}
		}
		// gpt-4o served three requests; claude and gpt-4o-mini one each, tie
		// broken by name; the model beyond the limit folds into "other".
		eqStrings(t, "series order", names, []string{"gpt-4o", "claude-sonnet", otherSeriesLabel})
		// The workflow trace has no model and is left out of a by-model chart.
		eq(t, "grouped total", total, 5)
	})

	t.Run("grouped percentile drops the tail instead of inventing other", func(t *testing.T) {
		res := series(t, &MetricsTimeSeriesQuery{Metric: "llm_p95_latency_ms", GroupBy: "provider", Granularity: "hour", Limit: 1})
		if len(res.Current) != 1 || res.Current[0].MetricName != "openai" {
			t.Fatalf("series = %+v, want only openai", res.Current)
		}
	})

	t.Run("kind filter reaches grouped LLM-call series and breakdowns", func(t *testing.T) {
		res := series(t, &MetricsTimeSeriesQuery{Metric: "llm_call_count", GroupBy: "provider", Granularity: "hour", Kinds: []string{"gateway"}, Limit: 1})
		names := []string{}
		total := 0.0
		for _, s := range res.Current {
			names = append(names, s.MetricName)
			for _, v := range values(s) {
				total += v
			}
		}
		// Gateway calls: openai twice, anthropic and cohere once each.
		eqStrings(t, "series order", names, []string{"openai", otherSeriesLabel})
		eq(t, "gateway llm calls", total, 4)

		q := NewMetricsBreakdownQuery(start, end, "llm_p95_latency_ms", "model", 10, true, nil, nil, nil)
		q.Kinds = []string{"agent"}
		b, err := NewMetricsBreakdownHandler(conn).Handle(tctx, q)
		if err != nil {
			t.Fatal(err)
		}
		rows := b.(MetricsBreakdownResult).Rows
		if len(rows) != 1 || rows[0].Key != "gpt-4o" {
			t.Fatalf("agent llm latency by model = %+v, want only gpt-4o", rows)
		}
		eq(t, "agent llm p95", rows[0].Value, 900)
	})

	t.Run("model table mixes request and LLM-call metrics per model", func(t *testing.T) {
		q := &MetricsTableQuery{StartTime: start, EndTime: end, GroupBy: "model", Limit: 10, Compare: true,
			Metrics: []string{"request_count", "total_cost", "llm_call_count", "llm_error_rate", "llm_p95_latency_ms", "ttft_p50"}}
		if err := q.Validate(); err != nil {
			t.Fatal(err)
		}
		res, err := NewMetricsTableHandler(conn).Handle(tctx, q)
		if err != nil {
			t.Fatal(err)
		}
		table := res.(MetricsTableResult)
		keys := []string{}
		for _, r := range table.Rows {
			keys = append(keys, r.Key)
		}
		// Ranked by requests: gpt-4o served A, B and the agent run F; ties
		// break by name.
		eqStrings(t, "rows", keys, []string{"gpt-4o", "claude-sonnet", "gpt-4o-mini"})
		if table.TotalGroups != 3 {
			t.Fatalf("total groups = %d, want 3", table.TotalGroups)
		}
		g := table.Rows[0].Values
		eq(t, "gpt-4o requests", g["request_count"], 3)
		eq(t, "gpt-4o cost", g["total_cost"], 0.01)
		eq(t, "gpt-4o llm calls", g["llm_call_count"], 3)
		eq(t, "gpt-4o llm error rate", g["llm_error_rate"], 1.0/3)
		eq(t, "gpt-4o ttft", g["ttft_p50"], 200)
		if table.Rows[0].Provider != "openai" {
			t.Fatalf("gpt-4o provider = %q", table.Rows[0].Provider)
		}
		// No streaming call for claude: the TTFT cell is empty, not 0.
		if _, ok := table.Rows[1].Values["ttft_p50"]; ok {
			t.Fatal("claude-sonnet has a TTFT value without any TTFT sample")
		}
		eq(t, "claude llm calls", table.Rows[1].Values["llm_call_count"], 1)
		// Previous window: only trace H, served by gpt-4o.
		eq(t, "gpt-4o previous requests", table.Rows[0].PreviousValues["request_count"], 1)
		eq(t, "claude previous requests", table.Rows[1].PreviousValues["request_count"], 0)
	})

	t.Run("kind table ranks ascending and refuses LLM-call metrics", func(t *testing.T) {
		q := &MetricsTableQuery{StartTime: start, EndTime: end, GroupBy: "kind", Metrics: []string{"p95_latency_ms", "request_count"}, Ascending: true}
		res, err := NewMetricsTableHandler(conn).Handle(tctx, q)
		if err != nil {
			t.Fatal(err)
		}
		rows := res.(MetricsTableResult).Rows
		// p95 by kind, fastest first: llm (500), workflow (2000), gateway, agent (5000).
		if len(rows) != 4 || rows[0].Key != "llm" || rows[len(rows)-1].Key != "agent" {
			t.Fatalf("kind rows = %+v", rows)
		}
		bad := &MetricsTableQuery{StartTime: start, EndTime: end, GroupBy: "kind", Metrics: []string{"request_count", "llm_call_count"}}
		if err := bad.Validate(); err == nil {
			t.Fatal("an LLM-call metric split by kind was accepted")
		}
	})

	t.Run("compare returns the previous window with its own timestamps", func(t *testing.T) {
		res := series(t, &MetricsTimeSeriesQuery{Metric: "request_count", Granularity: "hour", Compare: true})
		eqSlice(t, "previous requests per hour", values(res.Previous[0]), []float64{0, 0, 1})
		if !res.Previous[0].Buckets[0].Timestamp.Equal(t0.Add(-3 * time.Hour)) {
			t.Fatalf("previous series starts at %s, want %s", res.Previous[0].Buckets[0].Timestamp, t0.Add(-3*time.Hour))
		}
	})

	breakdown := func(t *testing.T, metric, groupBy string, compare bool) MetricsBreakdownResult {
		t.Helper()
		q := NewMetricsBreakdownQuery(start, end, metric, groupBy, 10, compare, nil, nil, nil)
		if err := q.Validate(); err != nil {
			t.Fatal(err)
		}
		res, err := NewMetricsBreakdownHandler(conn).Handle(tctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return res.(MetricsBreakdownResult)
	}
	rowMap := func(r MetricsBreakdownResult) map[string]float64 {
		out := map[string]float64{}
		for _, row := range r.Rows {
			out[row.Key] = row.Value
		}
		return out
	}

	t.Run("breakdown by kind", func(t *testing.T) {
		got := rowMap(breakdown(t, "requests", "kind", false))
		want := map[string]float64{"gateway": 3, "llm": 1, "workflow": 1, "agent": 1}
		eqMap(t, "requests by kind", got, want)
	})

	t.Run("a real group called other is not returned twice", func(t *testing.T) {
		// Kinds here are gateway (3), then agent, llm and workflow (1 each).
		// With room for every kind there is nothing to roll up.
		all := series(t, &MetricsTimeSeriesQuery{Metric: "request_count", GroupBy: "kind", Granularity: "hour", Limit: 10})
		seen := map[string]int{}
		total := 0.0
		for _, s := range all.Current {
			seen[s.MetricName]++
			for _, v := range values(s) {
				total += v
			}
		}
		for name, n := range seen {
			if n != 1 {
				t.Fatalf("series %q returned %d times", name, n)
			}
		}
		eq(t, "requests across kinds", total, 6)
	})

	t.Run("breakdown by model attributes the fallback to the model that answered", func(t *testing.T) {
		res := breakdown(t, "tokens", "model", false)
		eqMap(t, "tokens by model", rowMap(res), map[string]float64{"claude-sonnet": 600, "gpt-4o": 150 + 70, "gpt-4o-mini": 30})
		if res.TotalGroups != 3 {
			t.Fatalf("total groups = %d, want 3", res.TotalGroups)
		}
		for _, row := range res.Rows {
			if row.Key == "claude-sonnet" && row.Provider != "anthropic" {
				t.Fatalf("claude-sonnet dominant provider = %q, want anthropic", row.Provider)
			}
		}
	})

	t.Run("breakdown of llm errors by type and by provider key", func(t *testing.T) {
		eqMap(t, "llm errors by type", rowMap(breakdown(t, "llm_error_count", "error_type", false)), map[string]float64{"rate_limit": 1, "upstream_5xx": 1})
		eqMap(t, "llm calls by key", rowMap(breakdown(t, "llm_call_count", "provider_api_key_id", false)), map[string]float64{"key-1": 2})
	})

	t.Run("breakdown compare fills the previous value", func(t *testing.T) {
		res := breakdown(t, "requests", "trace_name", true)
		for _, row := range res.Rows {
			if row.Key == "gateway.chat.completion" {
				eq(t, "current", row.Value, 3)
				eq(t, "previous", row.PreviousValue, 1)
				return
			}
		}
		t.Fatalf("no gateway.chat.completion row in %+v", res.Rows)
	})
}

type fixtureSpan struct {
	at       time.Time
	trace    string
	span     string
	parent   string
	name     string
	durMs    int64
	status   string
	attrs    map[string]string
	resource map[string]string
}

func seedMetricsFixture(t *testing.T, conn driver.Conn, t0 time.Time) {
	t.Helper()
	tenant := func(id string, extra map[string]string) map[string]string {
		out := map[string]string{"tenant.id": id}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	env := map[string]string{"deployment.environment": "production"}
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

	spans := []fixtureSpan{
		// A: gateway success. The wrapper repeats the provider call's tokens
		// and is the only span carrying cost.
		{at: at(5), trace: "A", span: "A1", name: "gateway.chat.completion", durMs: 1000, status: "Ok", resource: env,
			attrs: tenant("t1", map[string]string{"model.served": "gpt-4o", "provider": "openai", "cost.estimated_usd": "0.01", "llm.tokens.input": "100", "llm.tokens.output": "50"})},
		{at: at(5), trace: "A", span: "A2", parent: "A1", name: "provider.openai.chat", durMs: 800, status: "Ok", resource: env,
			attrs: tenant("t1", map[string]string{"llm.request.model": "gpt-4o", "provider": "openai", "provider.api_key_id": "key-1", "llm.tokens.input": "100", "llm.tokens.output": "50", "llm.tokens.cache_read": "60", "llm.stream.time_to_first_token_ms": "200"})},

		// B: gateway error, rate limited upstream.
		{at: at(20), trace: "B", span: "B1", name: "gateway.chat.completion", durMs: 100, status: "Error", resource: env,
			attrs: tenant("t1", map[string]string{"model.requested": "gpt-4o"})},
		{at: at(20), trace: "B", span: "B2", parent: "B1", name: "provider.openai.chat", durMs: 50, status: "Error", resource: env,
			attrs: tenant("t1", map[string]string{"llm.request.model": "gpt-4o", "provider": "openai", "provider.api_key_id": "key-1", "error.type": "rate_limit", "http.status_code": "429"})},

		// C: fallback. The first provider failed, the second answered. The
		// request belongs to the model that answered, and counts as errored
		// because one of its spans failed.
		{at: at(70), trace: "C", span: "C1", name: "gateway.chat.completion", durMs: 3000, status: "Ok", resource: env,
			attrs: tenant("t1", nil)},
		{at: at(70), trace: "C", span: "C2", parent: "C1", name: "provider.cohere.chat", durMs: 500, status: "Error", resource: env,
			attrs: tenant("t1", map[string]string{"llm.request.model": "command-r", "provider": "cohere", "error.type": "upstream_5xx", "http.status_code": "503"})},
		{at: at(71), trace: "C", span: "C3", parent: "C1", name: "provider.anthropic.chat", durMs: 2000, status: "Ok", resource: env,
			attrs: tenant("t1", map[string]string{"llm.request.model": "claude-sonnet", "provider": "anthropic", "llm.tokens.input": "200", "llm.tokens.output": "400"})},

		// D: ingested from an SDK with OTel GenAI attribute names, the enum
		// status spelling, and the tenant on the resource only.
		{at: at(90), trace: "D", span: "D1", name: "app.chat", durMs: 500, status: "STATUS_CODE_OK",
			resource: tenant("t1", env),
			attrs:    map[string]string{"observation.type": "GENERATION", "gen_ai.request.model": "gpt-4o-mini", "gen_ai.system": "openai", "gen_ai.usage.input_tokens": "10", "gen_ai.usage.output_tokens": "20", "user.id": "u1", "session.id": "s1"}},

		// E: workflow run with a failed node under an Unset root.
		{at: at(160), trace: "E", span: "E1", name: "workflow.run", durMs: 2000, status: "Unset", resource: env, attrs: tenant("t1", nil)},
		{at: at(160), trace: "E", span: "E2", parent: "E1", name: "workflow.node.httpRequest", durMs: 400, status: "Error", resource: env, attrs: tenant("t1", nil)},

		// F: agent run, two turns, one model call. The turn span repeats the
		// call's tokens.
		{at: at(165), trace: "F", span: "F1", name: "agents.turn", durMs: 5000, status: "Ok", resource: env,
			attrs: tenant("t1", map[string]string{"trace.user_id": "u1", "trace.session_id": "s1"})},
		{at: at(165), trace: "F", span: "F2", parent: "F1", name: "agent.turn.1", durMs: 1000, status: "Ok", resource: env,
			attrs: tenant("t1", map[string]string{"llm.tokens.input": "30", "llm.tokens.output": "40"})},
		{at: at(165), trace: "F", span: "F3", parent: "F2", name: "provider.openai.chat", durMs: 900, status: "Ok", resource: env,
			attrs: tenant("t1", map[string]string{"llm.request.model": "gpt-4o", "provider": "openai", "llm.tokens.input": "30", "llm.tokens.output": "40"})},
		{at: at(166), trace: "F", span: "F4", parent: "F1", name: "agent.turn.2", durMs: 2000, status: "Ok", resource: env, attrs: tenant("t1", nil)},

		// Another tenant in the same window: must never be counted.
		{at: at(30), trace: "G", span: "G1", name: "gateway.chat.completion", durMs: 1000, status: "Ok", resource: env,
			attrs: tenant("t2", map[string]string{"model.served": "gpt-4o", "provider": "openai", "llm.tokens.input": "9999", "llm.tokens.output": "9999", "cost.estimated_usd": "99"})},

		// Previous window.
		{at: at(-30), trace: "H", span: "H1", name: "gateway.chat.completion", durMs: 1000, status: "Ok", resource: env,
			attrs: tenant("t1", map[string]string{"model.served": "gpt-4o", "provider": "openai", "llm.tokens.input": "7", "llm.tokens.output": "3"})},

		// Exactly at the exclusive end of the window.
		{at: at(180), trace: "I", span: "I1", name: "gateway.chat.completion", durMs: 1000, status: "Ok", resource: env,
			attrs: tenant("t1", map[string]string{"model.served": "gpt-4o", "provider": "openai"})},
	}

	batch, err := conn.PrepareBatch(context.Background(), "INSERT INTO otel_traces (Timestamp, TraceId, SpanId, ParentSpanId, SpanName, ServiceName, ResourceAttributes, SpanAttributes, Duration, StatusCode)")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range spans {
		if err := batch.Append(s.at, s.trace, s.span, s.parent, s.name, "gateway", s.resource, s.attrs, s.durMs*int64(time.Millisecond), s.status); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
}

func eq(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func eqSlice(t *testing.T, what string, got, want []float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
	for i := range got {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Fatalf("%s = %v, want %v", what, got, want)
		}
	}
}

func eqStrings(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func eqMap(t *testing.T, what string, got, want map[string]float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
	for k, v := range want {
		if math.Abs(got[k]-v) > 1e-9 {
			t.Fatalf("%s = %v, want %v", what, got, want)
		}
	}
}
