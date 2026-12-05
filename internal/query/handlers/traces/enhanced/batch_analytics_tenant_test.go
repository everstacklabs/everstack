package enhanced

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/everstacklabs/everstack/internal/database"
	traceshandler "github.com/everstacklabs/everstack/internal/query/handlers/traces"
)

type tenantRecordingConn struct {
	driver.Conn
	queries []string
	args    [][]any
}

func (c *tenantRecordingConn) Query(_ context.Context, q string, args ...any) (driver.Rows, error) {
	c.queries = append(c.queries, q)
	c.args = append(c.args, args)
	return tenantEmptyRows{}, nil
}
func (c *tenantRecordingConn) QueryRow(_ context.Context, q string, args ...any) driver.Row {
	c.queries = append(c.queries, q)
	c.args = append(c.args, args)
	return tenantEmptyRow{}
}

type tenantEmptyRows struct{ driver.Rows }

func (tenantEmptyRows) Next() bool   { return false }
func (tenantEmptyRows) Close() error { return nil }
func (tenantEmptyRows) Err() error   { return nil }

type tenantEmptyRow struct{ driver.Row }

func (tenantEmptyRow) Scan(...any) error { return nil }

func TestBatchAnalyticsScopesRawReadsAndResourceMetrics(t *testing.T) {
	c := &tenantRecordingConn{}
	h := NewBatchAnalyticsHandler(c)
	ctx := database.WithTenantSchema(context.Background(), "tenant-a")
	if _, err := h.Handle(ctx, &TraceAnalyticsQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.queryResourceMetrics(ctx, "trace", "tenant-a"); err != nil {
		t.Fatal(err)
	}
	clause, _ := traceshandler.TenantBridgeFilter("tenant-a")
	if len(c.queries) != 2 {
		t.Fatal(c.queries)
	}
	for i, q := range c.queries {
		if strings.Count(q, "FROM otel_traces") != 1 || strings.Count(q, clause) != 1 {
			t.Fatalf("unscoped raw read: %s", q)
		}
		if strings.Count(q, "?") != len(c.args[i]) {
			t.Fatalf("placeholder mismatch: %s %v", q, c.args[i])
		}
	}
	if !strings.Contains(c.queries[1], "FROM otel_resource_metrics") || !strings.Contains(c.queries[1], "TraceId IN (") {
		t.Fatal(c.queries[1])
	}
	if !reflect.DeepEqual(c.args[1], []any{"trace", "trace", "tenant-a", "tenant-a"}) {
		t.Fatal(c.args[1])
	}
}

func TestBatchAnalyticsFailsClosedWithoutTenant(t *testing.T) {
	if _, err := NewBatchAnalyticsHandler(nil).Handle(context.Background(), &TraceAnalyticsQuery{}); err != nil {
		t.Fatal(err)
	}
	if clause, args := traceshandler.TenantBridgeFilter(""); clause != "0" || len(args) != 0 {
		t.Fatalf("empty tenant: %s %v", clause, args)
	}
}
