package traces

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLinkedTracesFilterTheReturnedRootPreferredIdentity(t *testing.T) {
	conn := &recordingConn{}
	from, to := time.Unix(1, 0), time.Unix(2, 0)
	q := NewListTracesQuery("", from, to, "", "", "", "", "", "")
	q.FilterSessionID = "session' OR 1=1"
	q.FilterUserID = "user"
	q.Limit, q.Offset = 2, 4
	if _, err := NewListTracesHandler(conn).Handle(tenantCtx("tenant-a"), q); err != nil {
		t.Fatal(err)
	}
	assertRawReadsUseBridge(t, conn, "tenant-a")
	sql := conn.queries[0]
	// Filters must run after aggregation, preserving all spans and preferring
	// the root identity over a conflicting child identity, as the SELECT does.
	for _, fragment := range []string{
		rootPreferred(sessionSQL()) + " as session_id",
		rootPreferred(userSQL()) + " as user_id",
		"GROUP BY TraceId\n\t\tHAVING " + rootPreferred(userSQL()) + " = ? AND " + rootPreferred(sessionSQL()) + " = ?",
		"Timestamp >= fromUnixTimestamp64Nano(?) AND Timestamp <= fromUnixTimestamp64Nano(?)",
	} {
		if !strings.Contains(sql, fragment) {
			t.Fatalf("missing %q in:\n%s", fragment, sql)
		}
	}
	for _, alias := range append(append([]string{}, sessionAttrs...), userAttrs...) {
		if !strings.Contains(sql, "SpanAttributes['"+alias+"']") {
			t.Fatalf("missing canonical alias %s", alias)
		}
	}
	// One main read plus the two tenant-bridged identity pre-filters.
	if strings.Count(sql, "FROM otel_traces") != 3 || strings.Contains(sql, q.FilterSessionID) {
		t.Fatalf("unexpected raw read or interpolated identity:\n%s", sql)
	}
	want := []interface{}{
		"tenant-a", "tenant-a", from.UnixNano(), to.UnixNano(),
		"tenant-a", "tenant-a", q.FilterUserID,
		"tenant-a", "tenant-a", q.FilterSessionID,
		q.FilterUserID, q.FilterSessionID, 2, 4,
	}
	if !reflect.DeepEqual(conn.args[0], want) {
		t.Fatalf("args = %v, want %v", conn.args[0], want)
	}
}

func TestLinkedTracesFailClosedWithoutTenant(t *testing.T) {
	conn := &recordingConn{}
	q := NewListTracesQuery("", time.Time{}, time.Time{}, "", "", "", "", "", "")
	q.FilterSessionID, q.FilterUserID = "session", "user"
	if _, err := NewListTracesHandler(conn).Handle(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if len(conn.queries) != 0 {
		t.Fatal("queried raw spans without a tenant")
	}
}
