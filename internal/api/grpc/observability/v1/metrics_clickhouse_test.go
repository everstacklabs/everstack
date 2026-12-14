package v1

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/query"
	traceshandler "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestCostCoverageOnTheWire(t *testing.T) {
	known := traceshandler.MetricsDashboardResult{TotalCost: 2, PricedSpanCount: 1}
	free := traceshandler.MetricsDashboardResult{PricedSpanCount: 1}
	partial := traceshandler.MetricsDashboardResult{TotalCost: 1, PricedSpanCount: 1, UnpricedSpanCount: 1}
	for name, tc := range map[string]struct {
		current, previous traceshandler.MetricsDashboardResult
		want              float64
		unavailable       bool
	}{
		"missing":          {traceshandler.MetricsDashboardResult{}, known, 0, true},
		"partial current":  {partial, known, 0, true},
		"partial previous": {known, partial, 0, true},
		"zero baseline":    {known, free, 0, true},
		"free":             {free, known, -1, false},
		"unchanged":        {known, known, 0, false},
	} {
		d := metricsDeltasToProto(tc.current, tc.previous)
		if d.CostUnavailable != tc.unavailable || d.Cost != tc.want {
			t.Errorf("%s: %+v", name, d)
		}
	}
	s := sessionToProto(&traceshandler.SessionReadModel{TotalTokens: 57, PricedSpanCount: 1, UnpricedSpanCount: 2})
	u := userToProto(&traceshandler.UserReadModel{TotalTokens: 57, PricedSpanCount: 1, UnpricedSpanCount: 2})
	if s.TotalTokens != 57 || u.TotalTokens != 57 || s.PricedSpanCount != 1 || u.PricedSpanCount != 1 || s.UnpricedSpanCount != 2 || u.UnpricedSpanCount != 2 {
		t.Errorf("missing session or user coverage: %v, %v", s, u)
	}
}

// TestMetricsRPCs_ClickHouse drives the three metrics RPCs the way the admin
// app does: request message in, through the query bus (which validates), the
// handlers and the proto mapping, response message out.
//
//	EVS_TRACES_TEST_CLICKHOUSE_DSN=clickhouse://default:@127.0.0.1:9000/default \
//	  go test -run ClickHouse ./internal/api/grpc/observability/v1/
//
// The numbers themselves are asserted in depth by TestMetricsEngine_ClickHouse;
// this test exists to prove the wiring around the engine.
func TestMetricsRPCs_ClickHouse(t *testing.T) {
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
	db := "metricsrpc_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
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
	batch, err := conn.PrepareBatch(ctx, "INSERT INTO otel_traces (Timestamp, TraceId, SpanId, ParentSpanId, SpanName, ServiceName, ResourceAttributes, SpanAttributes, Duration, StatusCode)")
	if err != nil {
		t.Fatal(err)
	}
	add := func(at time.Time, trace, span, parent, name string, durMs int64, status string, attrs map[string]string) {
		t.Helper()
		attrs["tenant.id"] = "t1"
		if err := batch.Append(at, trace, span, parent, name, "gateway", map[string]string{"deployment.environment": "production"}, attrs, durMs*int64(time.Millisecond), status); err != nil {
			t.Fatal(err)
		}
	}
	// Current window: one successful and one failed gateway request, and a
	// workflow run. Previous window: one successful gateway request.
	add(t0.Add(5*time.Minute), "A", "A1", "", "gateway.chat.completion", 1000, "Ok", map[string]string{"cost.estimated_usd": "0.02"})
	add(t0.Add(5*time.Minute), "A", "A2", "A1", "provider.openai.chat", 800, "Ok", map[string]string{"llm.request.model": "gpt-4o", "provider": "openai", "llm.tokens.input": "100", "llm.tokens.output": "50", "llm.tokens.cache_read": "40", "llm.stream.time_to_first_token_ms": "120", "provider.api_key_id": "key-1"})
	add(t0.Add(70*time.Minute), "B", "B1", "", "gateway.chat.completion", 200, "Error", map[string]string{})
	add(t0.Add(70*time.Minute), "B", "B2", "B1", "provider.openai.chat", 150, "Error", map[string]string{"llm.request.model": "gpt-4o", "provider": "openai", "error.type": "rate_limit"})
	add(t0.Add(80*time.Minute), "W", "W1", "", "workflow.run", 4000, "Ok", map[string]string{})
	add(t0.Add(-30*time.Minute), "P", "P1", "", "gateway.chat.completion", 500, "Ok", map[string]string{})
	add(t0.Add(-30*time.Minute), "P", "P2", "P1", "provider.openai.chat", 400, "Ok", map[string]string{"llm.request.model": "gpt-4o", "provider": "openai", "llm.tokens.input": "10", "llm.tokens.output": "10"})
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}

	bus := query.NewQueryBus()
	bus.RegisterHandler(traceshandler.NewMetricsDashboardHandler(conn))
	bus.RegisterHandler(traceshandler.NewMetricsTimeSeriesHandler(conn))
	bus.RegisterHandler(traceshandler.NewMetricsBreakdownHandler(conn))
	bus.RegisterHandler(traceshandler.NewMetricsTableHandler(conn))
	rpcCtx := cqrs.WithSystem(database.WithTenantSchema(ctx, "t1"), &cqrs.System{QueryBus: bus})
	srv := CreateServerWithContext(rpcCtx)

	filter := func(kinds ...string) *tracespb.MetricsFilter {
		return &tracespb.MetricsFilter{StartTime: timestamppb.New(t0), EndTime: timestamppb.New(t0.Add(2 * time.Hour)), Kinds: kinds}
	}

	t.Run("dashboard with compare", func(t *testing.T) {
		resp, err := srv.GetMetricsDashboard(rpcCtx, connect.NewRequest(&tracespb.GetMetricsDashboardRequest{Filter: filter(), Compare: true}))
		if err != nil {
			t.Fatal(err)
		}
		d, prev, deltas := resp.Msg.GetDashboard(), resp.Msg.GetPrevious(), resp.Msg.GetDeltas()
		if d.GetTotalRequests() != 3 || d.GetTotalErrors() != 1 {
			t.Fatalf("requests=%d errors=%d, want 3 and 1", d.GetTotalRequests(), d.GetTotalErrors())
		}
		if d.GetTotalInputTokens() != 100 || d.GetTotalOutputTokens() != 50 || d.GetTotalTokens() != 150 || d.GetTotalCachedTokens() != 40 {
			t.Fatalf("tokens in=%d out=%d total=%d cached=%d", d.GetTotalInputTokens(), d.GetTotalOutputTokens(), d.GetTotalTokens(), d.GetTotalCachedTokens())
		}
		if d.GetTotalCost() != 0.02 {
			t.Fatalf("cost=%v, want 0.02", d.GetTotalCost())
		}
		if d.GetPricedSpanCount() != 1 || d.GetUnpricedSpanCount() != 0 || prev.GetPricedSpanCount() != 0 || prev.GetUnpricedSpanCount() != 1 || !deltas.GetCostUnavailable() {
			t.Errorf("cost coverage current %d/%d previous %d/%d unavailable %v", d.GetPricedSpanCount(), d.GetUnpricedSpanCount(), prev.GetPricedSpanCount(), prev.GetUnpricedSpanCount(), deltas.GetCostUnavailable())
		}
		if d.GetTotalLlmCalls() != 2 || d.GetTotalLlmErrors() != 1 || d.GetLlmErrorRate() != 0.5 {
			t.Fatalf("llm calls=%d errors=%d rate=%v", d.GetTotalLlmCalls(), d.GetTotalLlmErrors(), d.GetLlmErrorRate())
		}
		if d.GetTtftSamples() != 1 || d.GetTtftP50Ms() != 120 {
			t.Fatalf("ttft samples=%d p50=%v", d.GetTtftSamples(), d.GetTtftP50Ms())
		}
		if d.GetOutputTokensPerSec() != 50/0.8 {
			t.Fatalf("output tokens/sec=%v, want %v", d.GetOutputTokensPerSec(), 50/0.8)
		}
		if d.GetP99LatencyMs() <= d.GetP50LatencyMs() || d.GetLlmP95LatencyMs() <= 0 {
			t.Fatalf("latency percentiles look unmapped: p50=%v p99=%v llm p95=%v", d.GetP50LatencyMs(), d.GetP99LatencyMs(), d.GetLlmP95LatencyMs())
		}
		if prev.GetTotalRequests() != 1 || prev.GetTotalLlmCalls() != 1 {
			t.Fatalf("previous requests=%d llm calls=%d, want 1 and 1", prev.GetTotalRequests(), prev.GetTotalLlmCalls())
		}
		if deltas.GetRequests() != 2 || deltas.GetLlmCalls() != 1 {
			t.Fatalf("deltas requests=%v llm_calls=%v, want 2 (3 from 1) and 1 (2 from 1)", deltas.GetRequests(), deltas.GetLlmCalls())
		}
	})

	t.Run("dashboard filtered by kind", func(t *testing.T) {
		resp, err := srv.GetMetricsDashboard(rpcCtx, connect.NewRequest(&tracespb.GetMetricsDashboardRequest{Filter: filter("workflow")}))
		if err != nil {
			t.Fatal(err)
		}
		d := resp.Msg.GetDashboard()
		if d.GetTotalRequests() != 1 || d.GetTotalLlmCalls() != 0 || d.GetP50LatencyMs() != 4000 {
			t.Fatalf("workflow only: requests=%d llm calls=%d p50=%v", d.GetTotalRequests(), d.GetTotalLlmCalls(), d.GetP50LatencyMs())
		}
		if resp.Msg.GetPrevious() != nil || resp.Msg.GetDeltas() != nil {
			t.Fatal("previous and deltas must be absent without compare")
		}
	})

	t.Run("time series reports granularity, fill and limit", func(t *testing.T) {
		resp, err := srv.GetMetricsTimeSeries(rpcCtx, connect.NewRequest(&tracespb.GetMetricsTimeSeriesRequest{Filter: filter(), Metric: "request_count", Granularity: "1h", Compare: true}))
		if err != nil {
			t.Fatal(err)
		}
		m := resp.Msg
		if m.GetGranularity() != "hour" || !m.GetZeroFilled() {
			t.Fatalf("granularity=%q zero_filled=%v, want hour/true", m.GetGranularity(), m.GetZeroFilled())
		}
		if len(m.GetSeries()) != 1 || len(m.GetSeries()[0].GetBuckets()) != 2 {
			t.Fatalf("series=%v, want one series of two hourly buckets", m.GetSeries())
		}
		b := m.GetSeries()[0].GetBuckets()
		if b[0].GetValue() != 1 || b[1].GetValue() != 2 || !b[0].GetTimestamp().AsTime().Equal(t0) {
			t.Fatalf("buckets=%v, want 1 at %s then 2", b, t0)
		}
		if len(m.GetPreviousSeries()) != 1 {
			t.Fatalf("previous series missing with compare: %v", m.GetPreviousSeries())
		}

		grouped, err := srv.GetMetricsTimeSeries(rpcCtx, connect.NewRequest(&tracespb.GetMetricsTimeSeriesRequest{Filter: filter(), Metric: "request_count", GroupBy: "kind", Granularity: "hour", Limit: 1}))
		if err != nil {
			t.Fatal(err)
		}
		if len(grouped.Msg.GetSeries()) != 2 || grouped.Msg.GetSeries()[0].GetMetricName() != "gateway" || grouped.Msg.GetSeries()[1].GetMetricName() != "other" {
			t.Fatalf("grouped series=%v, want gateway then other", grouped.Msg.GetSeries())
		}
		if grouped.Msg.GetPreviousSeries() != nil {
			t.Fatal("previous series must be absent without compare")
		}

		rate, err := srv.GetMetricsTimeSeries(rpcCtx, connect.NewRequest(&tracespb.GetMetricsTimeSeriesRequest{Filter: filter(), Metric: "ttft_p50", Granularity: "hour"}))
		if err != nil {
			t.Fatal(err)
		}
		if rate.Msg.GetZeroFilled() || len(rate.Msg.GetSeries()[0].GetBuckets()) != 1 {
			t.Fatalf("ttft series must carry only the bucket that has samples: %v", rate.Msg)
		}
	})

	t.Run("breakdown maps rows and accepts provider keys", func(t *testing.T) {
		resp, err := srv.GetMetricsBreakdown(rpcCtx, connect.NewRequest(&tracespb.GetMetricsBreakdownRequest{Filter: filter(), Metric: "cost", GroupBy: "provider_api_key_id", Compare: true}))
		if err != nil {
			t.Fatal(err)
		}
		rows := resp.Msg.GetRows()
		if len(rows) != 1 || rows[0].GetKey() != "key-1" || rows[0].GetValue() != 0.02 || rows[0].GetProvider() != "openai" || rows[0].GetRequestCount() != 1 {
			t.Fatalf("rows=%v, want key-1 at 0.02 served by openai", rows)
		}
		if resp.Msg.GetTotalGroups() != 1 {
			t.Fatalf("total groups=%d, want 1", resp.Msg.GetTotalGroups())
		}
	})

	t.Run("an invalid metric and dimension pair is rejected", func(t *testing.T) {
		for _, req := range []*tracespb.GetMetricsTimeSeriesRequest{
			{Filter: filter(), Metric: "not_a_metric"},
			{Filter: filter(), Metric: "request_count", GroupBy: "error_type"},
			{Filter: filter(), Metric: "llm_call_count", GroupBy: "session"},
			{Filter: filter(), Metric: "request_count", GroupBy: "model'; DROP TABLE otel_traces; --"},
		} {
			if _, err := srv.GetMetricsTimeSeries(rpcCtx, connect.NewRequest(req)); err == nil {
				t.Fatalf("metric=%q group_by=%q was accepted", req.GetMetric(), req.GetGroupBy())
			}
		}
		if _, err := srv.GetMetricsBreakdown(rpcCtx, connect.NewRequest(&tracespb.GetMetricsBreakdownRequest{Filter: filter(), Metric: "cost", GroupBy: "status_code"})); err == nil {
			t.Fatal("request metric grouped by an LLM-call dimension was accepted")
		}
	})

	t.Run("another tenant sees nothing", func(t *testing.T) {
		otherCtx := cqrs.WithSystem(database.WithTenantSchema(ctx, "t2"), &cqrs.System{QueryBus: bus})
		resp, err := CreateServerWithContext(otherCtx).GetMetricsDashboard(otherCtx, connect.NewRequest(&tracespb.GetMetricsDashboardRequest{Filter: filter()}))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Msg.GetDashboard().GetTotalRequests() != 0 || resp.Msg.GetDashboard().GetTotalLlmCalls() != 0 {
			t.Fatalf("tenant t2 read tenant t1's data: %v", resp.Msg.GetDashboard())
		}
	})

	t.Run("cost rankings and comparisons", func(t *testing.T) {
		start := t0.Add(72 * time.Hour)
		f := &tracespb.MetricsFilter{StartTime: timestamppb.New(start), EndTime: timestamppb.New(start.Add(3 * time.Hour))}
		batch, err := conn.PrepareBatch(ctx, "INSERT INTO otel_traces (Timestamp,TraceId,SpanId,SpanName,SpanAttributes)")
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			hour             int
			id, model, price string
		}{
			{-1, "old", "mixed", "0.4"},
			{0, "known", "mixed", "0.2"}, {0, "partial", "mixed", ""},
			{1, "missing", "absent", ""}, {2, "cached", "free", "0"},
		} {
			a := map[string]string{"tenant.id": "t1", "llm.request.model": tc.model, "llm.tokens.input": "4", "cost_usd": tc.price}
			if err := batch.Append(start.Add(time.Duration(tc.hour)*time.Hour), tc.id, "one", "provider.test", a); err != nil {
				t.Fatal(err)
			}
		}
		if err := batch.Send(); err != nil {
			t.Fatal(err)
		}
		total, err := srv.GetMetricsTimeSeries(rpcCtx, connect.NewRequest(&tracespb.GetMetricsTimeSeriesRequest{
			Filter: f, Metric: "total_cost", Granularity: "hour",
		}))
		if err != nil {
			t.Fatal(err)
		}
		b := total.Msg.Series[0].Buckets
		if len(b) != 3 || b[0].Value != .2 || b[0].GetCostCoverage().GetUnpricedSpanCount() != 1 ||
			b[1].GetCostCoverage().GetPricedSpanCount() != 0 || b[1].GetCostCoverage().GetUnpricedSpanCount() != 1 ||
			b[2].GetCostCoverage().GetPricedSpanCount() != 1 || b[2].Value != 0 {
			t.Errorf("mixed, missing or measured zero bucket: %v", b)
		}
		avg, err := srv.GetMetricsTimeSeries(rpcCtx, connect.NewRequest(&tracespb.GetMetricsTimeSeriesRequest{
			Filter: f, Metric: "cost_per_request", Granularity: "hour", GroupBy: "model",
		}))
		if err != nil {
			t.Fatal(err)
		}
		if len(avg.Msg.Series) != 1 || avg.Msg.Series[0].MetricName != "free" || len(avg.Msg.Series[0].Buckets) != 1 || avg.Msg.Series[0].Buckets[0].Value != 0 {
			t.Errorf("averages without complete prices: %v", avg.Msg.Series)
		}
		rank, err := srv.GetMetricsBreakdown(rpcCtx, connect.NewRequest(&tracespb.GetMetricsBreakdownRequest{
			Filter: f, Metric: "cost", GroupBy: "model", Compare: true,
		}))
		if err != nil {
			t.Fatal(err)
		}
		rows := rank.Msg.Rows
		if rank.Msg.TotalGroups != 2 || len(rows) != 2 || rows[0].Key != "mixed" || rows[0].Value != .2 || rows[0].PreviousValue != .4 ||
			rows[0].GetCostCoverage().GetUnpricedSpanCount() != 1 || rows[0].GetPreviousCostCoverage().GetPricedSpanCount() != 1 ||
			rows[1].Key != "free" || rows[1].Value != 0 || rows[1].PreviousCostCoverage != nil {
			t.Errorf("cost ranking: %v", rank.Msg)
		}
		tab, err := srv.GetMetricsTable(rpcCtx, connect.NewRequest(&tracespb.GetMetricsTableRequest{
			Filter: f, Metrics: []string{"request_count", "total_cost", "cost_per_request"}, GroupBy: "model", Compare: true,
		}))
		if err != nil {
			t.Fatal(err)
		}
		if len(tab.Msg.Rows) != 3 {
			t.Fatalf("table: %v", tab.Msg)
		}
		for _, row := range tab.Msg.Rows {
			usd, hasCost := row.Values["total_cost"]
			per, hasAverage := row.Values["cost_per_request"]
			switch row.Key {
			case "mixed":
				if hasAverage || usd != .2 || row.PreviousValues["cost_per_request"] != .4 || row.GetCostCoverage().GetUnpricedSpanCount() != 1 || row.GetPreviousCostCoverage().GetPricedSpanCount() != 1 {
					t.Errorf("partial: %v", row)
				}
			case "free":
				if !hasAverage || !hasCost || usd != 0 || per != 0 {
					t.Errorf("free: %v", row)
				}
			case "absent":
				if hasAverage || hasCost || row.Values["request_count"] != 1 {
					t.Errorf("unpriced: %v", row)
				}
			default:
				t.Fatalf("unexpected model: %q", row.Key)
			}
		}
	})
}
