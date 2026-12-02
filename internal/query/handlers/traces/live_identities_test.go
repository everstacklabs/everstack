package traces

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func assertScopedRawReads(t *testing.T, sql string, args []interface{}, reads int) {
	t.Helper()
	if got := strings.Count(sql, "FROM otel_traces"); got != reads {
		t.Fatalf("raw reads = %d, want %d: %s", got, reads, sql)
	}
	bridge, _ := tenantBridgeFilter("t1")
	if n := strings.Count(sql, bridge); n != reads {
		t.Fatalf("tenant predicates = %d, raw reads = %d: %s", n, reads, sql)
	}
	if n := strings.Count(sql, HeartbeatExclusionSQL); n != reads {
		t.Fatalf("heartbeat exclusions = %d, raw reads = %d: %s", n, reads, sql)
	}
	if n := strings.Count(sql, "?"); n != len(args) {
		t.Fatalf("placeholders = %d, args = %v", n, args)
	}
	if strings.Contains(sql, "trace_sessions") || strings.Contains(sql, "trace_users") {
		t.Fatalf("legacy rollup read: %s", sql)
	}
}

func TestIdentitySQLLists(t *testing.T) {
	end := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	w := metricsWindow{TenantID: "t1", Start: end.Add(-24 * time.Hour), End: end}
	for _, kind := range []string{"session", "user"} {
		t.Run(kind, func(t *testing.T) {
			var data, count, grouped string
			var args, countArgs []interface{}
			statsWindow := identityStatsWindow(w, end)
			wantArgs := []interface{}{"t1", "t1", end.Add(-rawTraceRetention), w.End, w.Start, w.End}
			if kind == "session" {
				q := NewListSessionsQuery(w.Start, w.End, "u'1", "s'1", "total_cost", 50, 3)
				data, args, count, countArgs = listSessionsSQL(w, q, end)
				grouped, _ = groupedSessionsSQL(statsWindow, q, "", &w)
				wantArgs = append(wantArgs, "u'1", "%s'1%")
			} else {
				q := NewListUsersQuery(w.Start, w.End, "u'1", "total_cost", 50, 3)
				data, args, count, countArgs = listUsersSQL(w, q, end)
				grouped, _ = groupedUsersSQL(statsWindow, q, "", &w)
				wantArgs = append(wantArgs, "%u'1%")
			}
			assertScopedRawReads(t, data, args, 1)
			assertScopedRawReads(t, count, countArgs, 1)
			for _, sql := range []string{data, count} {
				if !strings.Contains(sql, "HAVING max(last_ts) >= ? AND min(ts) < ? AND ") {
					t.Fatalf("missing group overlap filter: %s", sql)
				}
			}
			if count != "SELECT count() FROM ("+grouped+")" || !reflect.DeepEqual(countArgs, wantArgs) {
				t.Fatalf("count does not reuse grouping/args: %s %v", count, countArgs)
			}
			if !reflect.DeepEqual(args, append(wantArgs, 50, 3)) {
				t.Fatalf("data args = %v", args)
			}
			if !strings.Contains(data, "ORDER BY total_cost DESC, "+kind+"_id ASC") || strings.Contains(data, "'1") {
				t.Fatalf("missing tiebreaker or interpolated value: %s", data)
			}
		})
	}
}

func TestIdentitySQLLookups(t *testing.T) {
	end := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	w := metricsWindow{TenantID: "t1", Start: end.Add(-rawTraceRetention), End: end}
	for _, identity := range []string{"session_id", "user_id"} {
		t.Run(identity, func(t *testing.T) {
			var sql string
			var args []interface{}
			if identity == "session_id" {
				sql, args = groupedSessionsSQL(w, &ListSessionsQuery{}, "id'1", nil)
			} else {
				sql, args = groupedUsersSQL(w, &ListUsersQuery{}, "id'1", nil)
			}
			assertScopedRawReads(t, sql, args, 2)
			want := []interface{}{"t1", "t1", w.Start, w.End, "t1", "t1", w.Start, w.End, "id'1", "id'1"}
			if !reflect.DeepEqual(args, want) {
				t.Fatalf("lookup args = %v, want %v", args, want)
			}
			if !strings.Contains(sql, "TraceId IN (SELECT DISTINCT TraceId") || !strings.Contains(sql, "HAVING "+identity+" = ?") || strings.Contains(sql, "id'1") {
				t.Fatalf("lookup must narrow spans and filter sample membership: %s", sql)
			}
		})
	}
}

func TestIdentityStatsWindowRetention(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	for _, end := range []time.Time{now, now.Add(-48 * time.Hour), now.Add(48 * time.Hour)} {
		t.Run(end.String(), func(t *testing.T) {
			w := metricsWindow{TenantID: "t1", Start: end.Add(-time.Hour), End: end}
			wantStart := now.Add(-rawTraceRetention)
			if end.After(now) {
				wantStart = end.Add(-rawTraceRetention)
			}
			for _, kind := range []string{"session", "user"} {
				var args, countArgs []interface{}
				if kind == "session" {
					_, args, _, countArgs = listSessionsSQL(w, &ListSessionsQuery{}, now)
				} else {
					_, args, _, countArgs = listUsersSQL(w, &ListUsersQuery{}, now)
				}
				want := []interface{}{"t1", "t1", wantStart, end, w.Start, end}
				if !reflect.DeepEqual(countArgs, want) || !reflect.DeepEqual(args, append(want, 50, 0)) {
					t.Fatalf("%s data args = %v, count args = %v", kind, args, countArgs)
				}
			}
		})
	}
}

func TestIdentityListDefaultActivityWindows(t *testing.T) {
	for _, kind := range []string{"session", "user"} {
		t.Run(kind, func(t *testing.T) {
			conn := &sessionListConn{}
			if kind == "session" {
				if _, err := NewListSessionsHandler(conn).Handle(tenantCtx("t1"), &ListSessionsQuery{}); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := NewListUsersHandler(conn).Handle(tenantCtx("t1"), &ListUsersQuery{}); err != nil {
					t.Fatal(err)
				}
			}
			wantDuration := 24 * time.Hour
			if kind == "user" {
				wantDuration = rawTraceRetention
			}
			if len(conn.args) != 2 {
				t.Fatalf("queries = %v", conn.queries)
			}
			for i, args := range conn.args {
				start, end := args[4].(time.Time), args[5].(time.Time)
				if end.Sub(start) != wantDuration || !args[2].(time.Time).Equal(end.Add(-rawTraceRetention)) || !args[3].(time.Time).Equal(end) {
					t.Fatalf("query %d windows = %v", i, args)
				}
			}
		})
	}
}

func TestMetricsWindowEmptyTenantFailsClosed(t *testing.T) {
	clause, args := tenantBridgeFilter("")
	if clause != "0" || len(args) != 0 {
		t.Fatalf("empty tenant bridge = %q %v", clause, args)
	}
	w := metricsWindow{Start: time.Unix(0, 0), End: time.Unix(3600, 0)}
	clause, args = w.where()
	if clause != "0 AND Timestamp >= ? AND Timestamp < ? AND "+HeartbeatExclusionSQL || !reflect.DeepEqual(args, []interface{}{w.Start, w.End}) {
		t.Fatalf("empty tenant window is not false: %q %v", clause, args)
	}
}

func TestIdentityWindowDefaultsAndRetention(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                           string
		start, end, wantStart, wantEnd time.Time
	}{
		{"defaults", time.Time{}, time.Time{}, now.Add(-24 * time.Hour), now},
		{"start only", now.Add(-48 * time.Hour), time.Time{}, now.Add(-48 * time.Hour), now},
		{"end only", time.Time{}, now.Add(-48 * time.Hour), now.Add(-72 * time.Hour), now.Add(-48 * time.Hour)},
		{"clamped", now.Add(-90 * 24 * time.Hour), now, now.Add(-rawTraceRetention), now},
		{"expired end", time.Time{}, now.Add(-60 * 24 * time.Hour), now.Add(-rawTraceRetention), now.Add(-60 * 24 * time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := identityWindow("t1", tc.start, tc.end, now)
			if w.TenantID != "t1" || !w.Start.Equal(tc.wantStart) || !w.End.Equal(tc.wantEnd) {
				t.Fatalf("window = %+v", w)
			}
		})
	}
}

func TestUserSortsAndPagination(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	for _, order := range []string{"", "trace_count", "total_cost", "first_seen", "session_count", "last_seen; DROP TABLE otel_traces"} {
		q := NewListUsersQuery(time.Time{}, time.Time{}, "", order, 0, -1)
		sql, args, _, _ := listUsersSQL(identityWindow("t1", time.Time{}, time.Time{}, now), q, now)
		want := order
		if order == "" || strings.Contains(order, ";") {
			want = "last_seen"
		}
		if !strings.Contains(sql, "ORDER BY "+want+" DESC, user_id ASC") || !reflect.DeepEqual(args[len(args)-2:], []interface{}{50, 0}) {
			t.Fatalf("sort/page = %s %v", sql, args)
		}
	}
}

func TestIdentityHandlersRejectEmptyIDs(t *testing.T) {
	if _, err := NewGetSessionHandler(nil).Handle(tenantCtx("t1"), NewGetSessionQuery("")); err == nil {
		t.Fatal("empty session id accepted")
	}
	if _, err := NewGetUserHandler(nil).Handle(tenantCtx("t1"), NewGetUserQuery("")); err == nil {
		t.Fatal("empty user id accepted")
	}
	if _, err := NewListSessionsHandler(nil).Handle(context.Background(), &ListSessionsQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewListUsersHandler(nil).Handle(context.Background(), &ListUsersQuery{}); err != nil {
		t.Fatal(err)
	}
}

// The output is also a reproducible production timing example.
func TestListSessionsSQLExample(t *testing.T) {
	end := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	w := metricsWindow{TenantID: "t1", Start: end.Add(-24 * time.Hour), End: end}
	sql, args, count, countArgs := listSessionsSQL(w, NewListSessionsQuery(w.Start, w.End, "", "", "", 50, 0), end)
	t.Logf("DATA SQL:\n%s\nDATA ARGS: %#v\nCOUNT SQL:\n%s\nCOUNT ARGS: %#v", sql, args, count, countArgs)
}

func TestTraceListExcludesHeartbeats(t *testing.T) {
	conn := &recordingConn{}
	q := NewListTracesQuery("t1", time.Unix(1, 0), time.Unix(2, 0), "", "", "", "", "", "")
	if _, err := NewListTracesHandler(conn).Handle(tenantCtx("t1"), q); err != nil {
		t.Fatal(err)
	}
	if len(conn.queries) != 1 || !strings.Contains(conn.queries[0], HeartbeatExclusionSQL) {
		t.Fatalf("trace list lacks heartbeat exclusion: %v", conn.queries)
	}
	assertRawReadsUseBridge(t, conn, "t1")
}
