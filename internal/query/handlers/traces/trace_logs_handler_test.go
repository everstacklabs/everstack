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
	noWindow     bool
	from, to     time.Time
}

func (c *traceLogConn) QueryRow(_ context.Context, sql string, args ...interface{}) driver.Row {
	c.metadataSQL, c.metadataArgs = sql, args
	return traceLogRow{correlation: c.correlation, err: c.lookupErr, noWindow: c.noWindow, from: c.from, to: c.to}
}

type traceLogRow struct {
	driver.Row
	correlation string
	err         error
	noWindow    bool
	from, to    time.Time
}

func (r traceLogRow) Err() error { return r.err }
func (r traceLogRow) Scan(dest ...interface{}) error {
	if r.err != nil {
		return r.err
	}
	if !r.noWindow {
		*dest[0].(*time.Time) = time.Unix(1700000000, 0)
		*dest[1].(*time.Time) = time.Unix(1700000060, 0)
		if !r.from.IsZero() {
			*dest[0].(*time.Time) = r.from
			*dest[1].(*time.Time) = r.to
		}
	}
	*dest[2].(*string) = r.correlation
	return nil
}

func TestTraceLogsTenantAndCorrelation(t *testing.T) {
	for _, tc := range []struct {
		name, session, correlation string
		lookupErr                  error
		noWindow                   bool
	}{
		{name: "trace only"},
		{name: "root correlation", correlation: "request-1"},
		{name: "session", session: "session-1"},
		{name: "both fallbacks", session: "session-1", correlation: "request-1"},
		{name: "lookup failure", session: "session-1", lookupErr: errors.New("unavailable")},
		{name: "no window", session: "session-1", correlation: "request-1", noWindow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &traceLogConn{correlation: tc.correlation, lookupErr: tc.lookupErr, noWindow: tc.noWindow}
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
			hasCorrelation := tc.correlation != "" && tc.lookupErr == nil && !tc.noWindow
			if strings.Contains(sql, "OR (TraceId = '' AND LogAttributes['correlation_id'] = ? AND Timestamp BETWEEN fromUnixTimestamp64Nano(?) AND fromUnixTimestamp64Nano(?))") != hasCorrelation {
				t.Fatalf("incorrect correlation fallback: %s", sql)
			}
			hasSession := tc.session != "" && tc.lookupErr == nil && !tc.noWindow
			if strings.Contains(sql, "OR (TraceId = '' AND (LogAttributes['session.id'] = ? OR LogAttributes['session_id'] = ? OR LogAttributes['gen_ai.conversation.id'] = ?) AND Timestamp BETWEEN fromUnixTimestamp64Nano(?) AND fromUnixTimestamp64Nano(?))") != hasSession {
				t.Fatalf("incorrect session fallback: %s", sql)
			}
			wantArgs := []interface{}{"tenant-a", "tenant-a", "trace-1"}
			if hasCorrelation {
				wantArgs = append(wantArgs, tc.correlation, time.Unix(1699999700, 0).UnixNano(), time.Unix(1700000360, 0).UnixNano())
			}
			if hasSession {
				wantArgs = append(wantArgs, tc.session, tc.session, tc.session, time.Unix(1699999700, 0).UnixNano(), time.Unix(1700000360, 0).UnixNano())
			}
			if !reflect.DeepEqual(args, wantArgs) {
				t.Fatalf("args = %v, want %v", args, wantArgs)
			}
			if !strings.Contains(c.metadataSQL, "ParentSpanId = '' AND "+correlationSQL()+" != ''") || !strings.Contains(c.metadataSQL, bridgeClause) {
				t.Fatalf("metadata lookup is not root and tenant scoped: %s", c.metadataSQL)
			}
			if !strings.Contains(c.metadataSQL, "min(Timestamp), max(addNanoseconds(Timestamp, toInt64(Duration)))") || !strings.HasSuffix(c.metadataSQL, "HAVING count() > 0") {
				t.Fatalf("metadata lookup does not include span end times: %s", c.metadataSQL)
			}
			if !reflect.DeepEqual(c.metadataArgs, []interface{}{"trace-1", "tenant-a", "tenant-a"}) {
				t.Fatalf("metadata args = %v", c.metadataArgs)
			}
		})
	}
}

func TestTraceLogsReusedCorrelationUsesEachTraceWindow(t *testing.T) {
	start := time.Date(2026, 12, 2, 12, 0, 0, 123456789, time.UTC)
	for _, tc := range []struct {
		traceID string
		start   time.Time
	}{
		{"older", start.Add(-time.Hour)},
		{"current", start},
	} {
		t.Run(tc.traceID, func(t *testing.T) {
			end := tc.start.Add(10 * time.Minute)
			c := &traceLogConn{correlation: "retry", from: tc.start, to: end}
			if _, err := NewTraceLogsHandler(c).Handle(tenantCtx("tenant-a"), NewGetTraceLogsQuery(tc.traceID, "")); err != nil {
				t.Fatal(err)
			}
			clause, _ := logtenant.Predicate("tenant-a")
			wantWhere := "WHERE " + clause + " AND (TraceId = ? OR (TraceId = '' AND LogAttributes['correlation_id'] = ? AND Timestamp BETWEEN fromUnixTimestamp64Nano(?) AND fromUnixTimestamp64Nano(?)))"
			if !strings.Contains(c.queries[0], wantWhere) {
				t.Fatalf("correlation must exclude logs carrying another TraceId and stay within the trace window: %s", c.queries[0])
			}
			wantArgs := []interface{}{"tenant-a", "tenant-a", tc.traceID, "retry", tc.start.Add(-5 * time.Minute).UnixNano(), end.Add(5 * time.Minute).UnixNano()}
			if !reflect.DeepEqual(c.args[0], wantArgs) {
				t.Fatalf("reused correlation window args = %v, want %v", c.args[0], wantArgs)
			}
			if !reflect.DeepEqual(c.metadataArgs, []interface{}{tc.traceID, "tenant-a", "tenant-a"}) {
				t.Fatalf("metadata must come from the requested trace and tenant: %v", c.metadataArgs)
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
