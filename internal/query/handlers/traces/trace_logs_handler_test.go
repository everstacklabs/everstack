package traces

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/query/handlers/logtenant"
)

type traceLogConn struct {
	recordingConn
	metadataSQL  string
	metadataArgs []interface{}
	correlation  string
	lookupErr    error
}

func (c *traceLogConn) QueryRow(_ context.Context, sql string, args ...interface{}) driver.Row {
	c.metadataSQL, c.metadataArgs = sql, args
	return traceLogRow{correlation: c.correlation, err: c.lookupErr}
}

type traceLogRow struct {
	driver.Row
	correlation string
	err         error
}

func (r traceLogRow) Err() error { return r.err }
func (r traceLogRow) Scan(dest ...interface{}) error {
	if r.err != nil {
		return r.err
	}
	*dest[0].(*time.Time) = time.Unix(1700000000, 0)
	*dest[1].(*time.Time) = time.Unix(1700000060, 0)
	*dest[2].(*string) = r.correlation
	return nil
}

func TestTraceLogsTenantAndCorrelation(t *testing.T) {
	for _, tc := range []struct {
		name, session, correlation string
		lookupErr                  error
	}{
		{name: "trace only"},
		{name: "root correlation", correlation: "request-1"},
		{name: "session", session: "session-1"},
		{name: "both fallbacks", session: "session-1", correlation: "request-1"},
		{name: "lookup failure", session: "session-1", lookupErr: errors.New("unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &traceLogConn{correlation: tc.correlation, lookupErr: tc.lookupErr}
			h := NewTraceLogsHandler(c)
			if _, err := h.Handle(tenantCtx("tenant-a"), NewGetTraceLogsQuery("trace-1", tc.session)); err != nil {
				t.Fatal(err)
			}
			if len(c.queries) != 1 {
				t.Fatalf("log queries = %d", len(c.queries))
			}
			sql, args := c.queries[0], c.args[0]
			clause, _ := logtenant.Predicate("tenant-a")
			if !strings.Contains(sql, "WHERE "+clause+" AND (TraceId = ?") {
				t.Fatalf("fallbacks are not all tenant scoped: %s", sql)
			}
			if len(args) < 3 || !reflect.DeepEqual(args[:3], []interface{}{"tenant-a", "tenant-a", "trace-1"}) {
				t.Fatalf("tenant/trace args = %v", args)
			}
			if strings.Count(sql, "?") != len(args) {
				t.Fatalf("placeholder/arg mismatch: %s %v", sql, args)
			}
			hasCorrelation := tc.correlation != "" && tc.lookupErr == nil
			if strings.Contains(sql, "OR LogAttributes['correlation_id'] = ?") != hasCorrelation {
				t.Fatalf("incorrect correlation fallback: %s", sql)
			}
			hasSession := tc.session != "" && tc.lookupErr == nil
			if strings.Contains(sql, "Timestamp BETWEEN ? AND ?") != hasSession {
				t.Fatalf("incorrect session fallback: %s", sql)
			}
			wantArgs := []interface{}{"tenant-a", "tenant-a", "trace-1"}
			if hasCorrelation {
				wantArgs = append(wantArgs, tc.correlation)
			}
			if hasSession {
				wantArgs = append(wantArgs, tc.session, tc.session, tc.session, time.Unix(1699999940, 0), time.Unix(1700000120, 0))
			}
			if !reflect.DeepEqual(args, wantArgs) {
				t.Fatalf("args = %v, want %v", args, wantArgs)
			}
			if !strings.Contains(c.metadataSQL, "ParentSpanId = '' AND "+correlationSQL()+" != ''") || !strings.Contains(c.metadataSQL, bridgeClause) {
				t.Fatalf("metadata lookup is not root and tenant scoped: %s", c.metadataSQL)
			}
			if !reflect.DeepEqual(c.metadataArgs, []interface{}{"trace-1", "tenant-a", "tenant-a"}) {
				t.Fatalf("metadata args = %v", c.metadataArgs)
			}
		})
	}
}

func TestTraceLogsWithoutTenantReturnsNothing(t *testing.T) {
	// A nil connection also proves that no query runs without tenant context.
	result, err := NewTraceLogsHandler(nil).Handle(context.Background(), NewGetTraceLogsQuery("trace-1", "session-1"))
	if err != nil || len(result.([]query.TraceLogReadModel)) != 0 {
		t.Fatalf("result = %v, err = %v", result, err)
	}
}
