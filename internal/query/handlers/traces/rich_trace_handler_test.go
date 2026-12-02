package traces

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRichTraceListPagesWholeTracesWithAliasesAndTenantIsolation(t *testing.T) {
	session, user := "session' OR 1=1", "user"
	from, to := time.Unix(1, 0), time.Unix(2, 0)
	filter := TraceFilter{SessionID: &session, UserID: &user, TraceIDs: []string{"one", "two"}, FromTime: &from, ToTime: &to, Limit: 2, Offset: 4}
	sql, args := buildRichTraceListSQL("tenant-a", filter)
	for _, fragment := range []string{
		"SELECT TraceId FROM otel_traces WHERE " + bridgeClause + " GROUP BY TraceId HAVING countIf(",
		sessionSQL() + " = ?", userSQL() + " = ?",
		"ORDER BY min(Timestamp) DESC, TraceId DESC LIMIT ? OFFSET ?)",
		"WHERE " + bridgeClause + " AND TraceId IN (",
	} {
		if !strings.Contains(sql, fragment) {
			t.Fatalf("missing %q in:\n%s", fragment, sql)
		}
	}
	for _, alias := range append(append([]string{}, sessionAttrs...), userAttrs...) {
		if !strings.Contains(sql, alias) {
			t.Fatalf("missing alias %s", alias)
		}
	}
	if strings.Contains(sql, session) {
		t.Fatal("session was interpolated")
	}
	if strings.Count(sql, "FROM otel_traces") != 2 || strings.Count(sql, bridgeClause) != 2 {
		t.Fatal("every raw read must be tenant-scoped")
	}
	if strings.Count(sql, "LIMIT") != 1 || strings.Count(sql, "?") != len(args) {
		t.Fatalf("bad pagination or parameter count: %s %v", sql, args)
	}
	want := []interface{}{"tenant-a", "tenant-a", "tenant-a", "tenant-a", "one", "two", session, user, from, to, 2, 4}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
}

func TestRichTraceListFailsClosedWithoutTenant(t *testing.T) {
	traces, err := NewRichTraceQueryHandler(nil).ListTraces(context.Background(), TraceFilter{})
	if err != nil || len(traces) != 0 {
		t.Fatalf("got %v, %v", traces, err)
	}
}

func TestResourceUtilizationUsesScopedDistinctTraceSubquery(t *testing.T) {
	conn := &recordingConn{}
	_, err := NewResourceUtilizationHandler(conn).Handle(tenantCtx("inst-1"), &ResourceUtilizationQuery{TraceID: "trace"})
	if err != nil {
		t.Fatal(err)
	}
	assertRawReadsUseBridge(t, conn, "inst-1")
	if !strings.Contains(conn.queries[0], "SELECT DISTINCT TraceId FROM otel_traces WHERE TraceId = ? AND "+bridgeClause) {
		t.Fatal(conn.queries[0])
	}
	if !reflect.DeepEqual(conn.args[0], []interface{}{"trace", "inst-1", "inst-1", "trace"}) {
		t.Fatal(conn.args)
	}
	if _, err := NewResourceUtilizationHandler(nil).Handle(context.Background(), &ResourceUtilizationQuery{}); err != nil {
		t.Fatal(err)
	}
}
