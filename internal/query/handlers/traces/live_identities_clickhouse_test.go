package traces

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/google/uuid"
)

func liveIdentityTestConn(t *testing.T) driver.Conn {
	t.Helper()
	dsn := os.Getenv("EVS_TRACES_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("EVS_TRACES_TEST_CLICKHOUSE_DSN not set")
	}
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	db := "liveidentities_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec(context.Background(), "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+db) })
	if err := admin.Exec(context.Background(), `CREATE TABLE `+db+`.otel_traces (
		Timestamp DateTime64(9), TraceId String, SpanId String, ParentSpanId String,
		SpanName LowCardinality(String), ServiceName LowCardinality(String),
		ResourceAttributes Map(LowCardinality(String), String),
		SpanAttributes Map(LowCardinality(String), String),
		Duration Int64, StatusCode LowCardinality(String)
	) ENGINE = MergeTree ORDER BY (ServiceName, Timestamp)`); err != nil {
		t.Fatal(err)
	}
	opts.Auth.Database = db
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestLiveIdentities_ClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	now := time.Now().UTC().Truncate(time.Second)
	start, end := now.Add(-72*time.Hour), now.Add(-30*time.Minute)
	recent := now.Add(-time.Hour)
	attrs := func(tenant string, pairs ...string) map[string]string {
		m := map[string]string{"tenant.id": tenant}
		for i := 0; i < len(pairs); i += 2 {
			m[pairs[i]] = pairs[i+1]
		}
		return m
	}
	env := map[string]string{"tenant.id": "t1", "deployment.environment": "production"}
	spans := []fixtureSpan{
		// Only the root has the shared session/user ids. All usage is on
		// the child generation, whose different ids must not win membership.
		{at: recent, trace: "recent", span: "root", name: "gateway.chat.completion", durMs: 1000, status: "Ok", resource: env,
			attrs: attrs("t1", "session.id", "shared", "user.id", "user")},
		{at: recent.Add(time.Second), trace: "recent", span: "child", parent: "root", name: "provider.openai.chat", durMs: 200, status: "Error", resource: env,
			attrs: attrs("t1", "session.id", "child-session", "user.id", "child-user", "llm.request.model", "gpt-test", "llm.tokens.input", "100", "llm.tokens.output", "20", "llm.tokens.cache_read", "7", "cost.estimated_usd", "0.25")},
		// Same session began three days ago, outside a 24-hour activity filter.
		{at: now.Add(-72 * time.Hour), trace: "old", span: "old-root", name: "gateway.chat.completion", durMs: 500, status: "Ok", resource: env,
			attrs: attrs("t1", "session.id", "shared", "user.id", "user", "model.served", "gpt-test", "llm.tokens.input", "7", "llm.tokens.output", "3", "cost.estimated_usd", "0.5")},
		// Same trace, session and user ids in another tenant, with a foreign
		// home resource tenant, must never merge into t1.
		{at: recent, trace: "recent", span: "foreign-root", name: "gateway.chat.completion", durMs: 3000, status: "Ok", resource: env,
			attrs: attrs("t2", "session.id", "shared", "user.id", "user", "llm.tokens.input", "900", "llm.tokens.output", "90", "cost.estimated_usd", "9")},
		// Resource-only tenant exercises the self-hosted heartbeat bridge.
		{at: recent, trace: "heartbeat", span: "heartbeat", name: "telemetry.heartbeat", durMs: 100, status: "Error", resource: env,
			attrs: map[string]string{"session.id": "shared", "user.id": "user", "llm.tokens.input": "9999"}},
		{at: start.Add(-time.Second), trace: "before", span: "before", name: "gateway.chat.completion", durMs: 100, status: "Ok", resource: env,
			attrs: attrs("t1", "session.id", "old-only", "user.id", "old-only", "llm.tokens.input", "9999")},
		{at: now.Add(-10 * 24 * time.Hour), trace: "ten-day", span: "ten-day", name: "gateway.chat.completion", durMs: 100, status: "Ok", resource: env,
			attrs: attrs("t1", "session.id", "ten-day", "user.id", "ten-day")},
		{at: end, trace: "edge", span: "edge", name: "gateway.chat.completion", durMs: 100, status: "Ok", resource: env,
			attrs: attrs("t1", "session.id", "exclusive-end", "user.id", "exclusive-end")},
		{at: now.Add(-31 * 24 * time.Hour), trace: "expired", span: "expired", name: "gateway.chat.completion", durMs: 100, status: "Ok", resource: env,
			attrs: attrs("t1", "session.id", "expired", "user.id", "expired")},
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

	listSessions := func(t *testing.T, tenant string, from, to time.Time, user, search string) SessionListResult {
		t.Helper()
		res, err := NewListSessionsHandler(conn).Handle(tenantCtx(tenant), NewListSessionsQuery(from, to, user, search, "", 50, 0))
		if err != nil {
			t.Fatal(err)
		}
		return res.(SessionListResult)
	}
	t.Run("all session fields and tenant isolation", func(t *testing.T) {
		for _, tenant := range []string{"t1", "t2"} {
			res := listSessions(t, tenant, start, end, "user", "shared")
			if res.TotalCount != 1 || len(res.Sessions) != 1 {
				t.Fatalf("%s sessions = %+v", tenant, res)
			}
			s := res.Sessions[0]
			if s.TenantID != tenant || s.SessionID != "shared" || s.UserID != "user" {
				t.Fatalf("identity = %+v", s)
			}
			if tenant == "t2" {
				if s.TraceCount != 1 || s.TotalInputTokens != 900 || s.TotalCost != 9 || s.ErrorCount != 0 {
					t.Fatalf("foreign session = %+v", s)
				}
				continue
			}
			if s.TraceCount != 2 || s.TotalInputTokens != 107 || s.TotalOutputTokens != 23 || s.ErrorCount != 1 || s.TotalDurationNs != 1500*uint64(time.Millisecond) || s.TotalCost != 0.75 {
				t.Fatalf("session totals = %+v", s)
			}
			if !s.FirstTraceAt.Equal(now.Add(-72*time.Hour)) || !s.LastTraceAt.Equal(recent.Add(time.Second)) || s.Environment != "production" || len(s.Tags) != 0 || !reflect.DeepEqual(s.Models, []string{"gpt-test"}) || !reflect.DeepEqual(s.Kinds, []string{"gateway"}) {
				t.Fatalf("session metadata = %+v", s)
			}
		}
	})
	t.Run("user fields and tenant isolation", func(t *testing.T) {
		for _, tenant := range []string{"t1", "t2"} {
			res, err := NewListUsersHandler(conn).Handle(tenantCtx(tenant), NewListUsersQuery(start, end, "user", "session_count", 50, 0))
			if err != nil {
				t.Fatal(err)
			}
			u := res.(UserListResult)
			if u.TotalCount != 1 || len(u.Users) != 1 || u.Users[0].TenantID != tenant || u.Users[0].SessionCount != 1 {
				t.Fatalf("users = %+v", u)
			}
			v := u.Users[0]
			if tenant == "t1" {
				if v.TraceCount != 2 || v.TotalTokens != 130 || v.TotalCost != 0.75 || v.ErrorRate != 0.5 || v.AvgLatencyNs != 750*uint64(time.Millisecond) || !v.FirstSeen.Equal(now.Add(-72*time.Hour)) || !v.LastSeen.Equal(recent.Add(time.Second)) {
					t.Fatalf("user = %+v", v)
				}
			} else if v.TraceCount != 1 || v.TotalTokens != 990 || v.TotalCost != 9 || v.ErrorRate != 0 {
				t.Fatalf("foreign user = %+v", v)
			}
		}
	})
	t.Run("defaults half open window filters and pagination", func(t *testing.T) {
		res := listSessions(t, "t1", time.Time{}, time.Time{}, "", "shared")
		if res.TotalCount != 1 || len(res.Sessions) != 1 || res.Sessions[0].TraceCount != 2 || res.Sessions[0].TotalInputTokens != 107 || !res.Sessions[0].FirstTraceAt.Equal(now.Add(-72*time.Hour)) {
			t.Fatalf("default window = %+v", res)
		}
		if res := listSessions(t, "t1", start, end, "", "exclusive-end"); res.TotalCount != 0 || len(res.Sessions) != 0 {
			t.Fatalf("exclusive end included: %+v", res)
		}
		if res := listSessions(t, "t1", start, end, "child-user", ""); res.TotalCount != 0 {
			t.Fatalf("child user won session membership: %+v", res)
		}
		res2, err := NewListSessionsHandler(conn).Handle(tenantCtx("t1"), NewListSessionsQuery(start, end, "", "shared", "", 1, 1))
		if err != nil {
			t.Fatal(err)
		}
		if r := res2.(SessionListResult); r.TotalCount != 1 || len(r.Sessions) != 0 {
			t.Fatalf("pagination = %+v", r)
		}
	})
	t.Run("24 hour activity preserves full session and user stats", func(t *testing.T) {
		from := now.Add(-24 * time.Hour)
		res := listSessions(t, "t1", from, end, "", "")
		if res.TotalCount != 1 || len(res.Sessions) != 1 {
			t.Fatalf("24 hour sessions include inactive identities: %+v", res)
		}
		s := res.Sessions[0]
		if s.SessionID != "shared" || s.TraceCount != 2 || s.TotalInputTokens != 107 || s.TotalCost != 0.75 || !s.FirstTraceAt.Equal(now.Add(-72*time.Hour)) {
			t.Fatalf("clipped session stats: %+v", s)
		}
		resUsers, err := NewListUsersHandler(conn).Handle(tenantCtx("t1"), NewListUsersQuery(from, end, "", "", 50, 0))
		if err != nil {
			t.Fatal(err)
		}
		users := resUsers.(UserListResult)
		if users.TotalCount != 1 || len(users.Users) != 1 {
			t.Fatalf("24 hour users include inactive identities: %+v", users)
		}
		u := users.Users[0]
		if u.UserID != "user" || u.TraceCount != 2 || u.TotalTokens != 130 || u.TotalCost != 0.75 || !u.FirstSeen.Equal(now.Add(-72*time.Hour)) {
			t.Fatalf("clipped user stats: %+v", u)
		}
	})
	t.Run("users default to full retention", func(t *testing.T) {
		res, err := NewListUsersHandler(conn).Handle(tenantCtx("t1"), NewListUsersQuery(time.Time{}, time.Time{}, "", "", 50, 0))
		if err != nil {
			t.Fatal(err)
		}
		users := res.(UserListResult)
		if users.TotalCount != 4 || len(users.Users) != 4 {
			t.Fatalf("default users = %+v", users)
		}
		for _, u := range users.Users {
			if u.UserID == "ten-day" && u.TraceCount == 1 && u.LastSeen.Equal(now.Add(-10*24*time.Hour)) {
				return
			}
		}
		t.Fatalf("default users omit ten-day-old user: %+v", users)
	})
	t.Run("by id pushdown preserves children and root membership", func(t *testing.T) {
		for _, tenant := range []string{"t1", "t2"} {
			s, err := NewGetSessionHandler(conn).Handle(tenantCtx(tenant), NewGetSessionQuery("shared"))
			if err != nil {
				t.Fatal(err)
			}
			u, err := NewGetUserHandler(conn).Handle(tenantCtx(tenant), NewGetUserQuery("user"))
			if err != nil {
				t.Fatal(err)
			}
			wantTraces, wantTokens := uint32(2), uint64(107)
			if tenant == "t2" {
				wantTraces, wantTokens = 1, 900
			}
			if v := s.(SessionReadModel); v.TraceCount != wantTraces || v.TotalInputTokens != wantTokens {
				t.Fatalf("get session = %+v", v)
			}
			if v := u.(UserReadModel); v.TraceCount != wantTraces || v.TotalTokens != wantTokens+map[string]uint64{"t1": 23, "t2": 90}[tenant] {
				t.Fatalf("get user = %+v", v)
			}
		}
		for _, id := range []string{"child-session", "expired", "missing"} {
			if _, err := NewGetSessionHandler(conn).Handle(tenantCtx("t1"), NewGetSessionQuery(id)); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("session %s: %v", id, err)
			}
		}
		for _, id := range []string{"child-user", "expired", "missing"} {
			if _, err := NewGetUserHandler(conn).Handle(tenantCtx("t1"), NewGetUserQuery(id)); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("user %s: %v", id, err)
			}
		}
	})
}
