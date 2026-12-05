package traces

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/everstacklabs/everstack/internal/database"
)

// The p95 / TTFT / trace-name reads filtered raw spans on
// ResourceAttributes['tenant.id'] alone. In prod that attribute is blank on
// most tenant spans (the populated one is SpanAttributes['tenant.id']), so
// p95 and TTFT read 0 for cloud tenants. Every raw otel_traces read in these
// handlers must use tenantBridgeFilter.

type recordingConn struct {
	driver.Conn
	queries []string
	args    [][]any
}

func (c *recordingConn) Query(_ context.Context, q string, args ...any) (driver.Rows, error) {
	c.queries = append(c.queries, q)
	c.args = append(c.args, args)
	return emptyRows{}, nil
}

type emptyRows struct{ driver.Rows }

func (emptyRows) Next() bool   { return false }
func (emptyRows) Close() error { return nil }
func (emptyRows) Err() error   { return nil }

const bridgeClause = "(SpanAttributes['tenant.id'] = ? OR (SpanAttributes['tenant.id'] = '' AND ResourceAttributes['tenant.id'] = ?))"

func assertRawReadsUseBridge(t *testing.T, c *recordingConn, tenant string) {
	t.Helper()
	raw := 0
	for i, q := range c.queries {
		if !strings.Contains(q, "FROM otel_traces") {
			continue
		}
		raw++
		if !strings.Contains(q, bridgeClause) {
			t.Fatalf("raw span query %d is not tenant-bridged:\n%s", i, q)
		}
		if n := strings.Count(q, "?"); n != len(c.args[i]) {
			t.Fatalf("raw span query %d has %d placeholders but %d args", i, n, len(c.args[i]))
		}
		seen := 0
		for _, a := range c.args[i] {
			if a == tenant {
				seen++
			}
		}
		// Each read of otel_traces binds the tenant twice (span attribute and
		// resource fallback); a kind filter on LLM-call metrics adds a second,
		// equally scoped read inside the same statement.
		if reads := strings.Count(q, "FROM otel_traces"); seen != 2*reads {
			t.Fatalf("raw span query %d binds the tenant %d times for %d otel_traces reads, want %d", i, seen, reads, 2*reads)
		}
		if strings.Count(q, bridgeClause) != strings.Count(q, "FROM otel_traces") {
			t.Fatalf("raw span query %d has an otel_traces read that is not tenant-bridged:\n%s", i, q)
		}
	}
	if raw == 0 {
		t.Fatal("no raw otel_traces query ran; the test is not exercising the fix")
	}
}

func tenantCtx(tenant string) context.Context {
	return database.WithTenantSchema(context.Background(), tenant)
}

func TestMetricsDashboard_ReadsUseSpanTenant(t *testing.T) {
	c := &recordingConn{}
	h := NewMetricsDashboardHandler(c)
	end := time.Now()
	q := &MetricsDashboardQuery{StartTime: end.Add(-time.Hour), EndTime: end, Models: []string{"m"}, Environments: []string{"production"}, Kinds: []string{"gateway"}}
	if _, err := h.Handle(tenantCtx("inst-1"), q); err != nil {
		t.Fatal(err)
	}
	if len(c.queries) != 2 {
		t.Fatalf("dashboard ran %d queries, want one per population (2)", len(c.queries))
	}
	assertRawReadsUseBridge(t, c, "inst-1")
}

func TestMetricsTimeSeries_ReadsUseSpanTenant(t *testing.T) {
	for _, metric := range []string{"request_count", "p95_latency_ms", "total_cost", "ttft_p50", "ttft_p95", "llm_error_rate"} {
		c := &recordingConn{}
		h := NewMetricsTimeSeriesHandler(c)
		end := time.Now()
		q := &MetricsTimeSeriesQuery{StartTime: end.Add(-time.Hour), EndTime: end, Metric: metric, Granularity: "hour", Providers: []string{"openai"}, Kinds: []string{"gateway", "agent"}, Compare: true}
		if _, err := h.Handle(tenantCtx("inst-1"), q); err != nil {
			t.Fatal(err)
		}
		if len(c.queries) != 2 {
			t.Fatalf("%s: ran %d queries, want current + previous", metric, len(c.queries))
		}
		assertRawReadsUseBridge(t, c, "inst-1")
	}
}

func TestMetricsBreakdown_ReadsUseSpanTenant(t *testing.T) {
	for _, groupBy := range []string{"trace_name", "model", "provider_api_key_id", "user"} {
		c := &recordingConn{}
		end := time.Now()
		w := metricsWindow{TenantID: "inst-1", Start: end.Add(-time.Hour), End: end}
		for _, restrict := range [][]string{nil, {"chat", "other"}} {
			q := metricBreakdownQuery{Metric: "requests", GroupBy: groupBy, Limit: 5, Filters: metricsFilters{Environments: []string{"production"}}, RestrictKeys: restrict}
			if _, err := queryBreakdown(context.Background(), c, w, q); err != nil {
				t.Fatal(err)
			}
		}
		assertRawReadsUseBridge(t, c, "inst-1")
	}
}

func TestMetricsTable_ReadsUseSpanTenant(t *testing.T) {
	c := &recordingConn{}
	end := time.Now()
	q := &MetricsTableQuery{StartTime: end.Add(-time.Hour), EndTime: end, GroupBy: "model", Metrics: []string{"request_count", "llm_p95_latency_ms"}, Kinds: []string{"gateway"}, Compare: true}
	if _, err := NewMetricsTableHandler(c).Handle(tenantCtx("inst-1"), q); err != nil {
		t.Fatal(err)
	}
	assertRawReadsUseBridge(t, c, "inst-1")
	if _, err := NewMetricsTableHandler(&recordingConn{}).Handle(context.Background(), q); err != nil {
		t.Fatal(err)
	}
}

// No tenant in the context must answer empty without touching ClickHouse:
// an unscoped read would return every tenant's metrics.
func TestMetricsHandlers_FailClosedWithoutTenant(t *testing.T) {
	end := time.Now()
	c := &recordingConn{}
	if _, err := NewMetricsDashboardHandler(c).Handle(context.Background(), &MetricsDashboardQuery{StartTime: end.Add(-time.Hour), EndTime: end, Compare: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewMetricsTimeSeriesHandler(c).Handle(context.Background(), &MetricsTimeSeriesQuery{StartTime: end.Add(-time.Hour), EndTime: end, Metric: "request_count"}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewMetricsBreakdownHandler(c).Handle(context.Background(), &MetricsBreakdownQuery{StartTime: end.Add(-time.Hour), EndTime: end, Metric: "requests", GroupBy: "model", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if len(c.queries) != 0 {
		t.Fatalf("ran %d queries without a tenant, want 0", len(c.queries))
	}
}
