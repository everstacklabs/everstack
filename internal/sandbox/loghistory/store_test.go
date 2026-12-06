package loghistory

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

// seed writes blocks for two tenants into store. Tenant "other" owns a
// sandbox with the SAME id as tenant "t1", so only the tenant predicate
// separates them.
func seed(t *testing.T, store Writer, now time.Time) {
	t.Helper()
	exit := func(c int32) *int32 { return &c }
	var rows []Row
	add := func(tenant string, ts time.Time, block string, lines ...Row) {
		for i, l := range lines {
			l.TenantID, l.SandboxID, l.SessionID = tenant, "sb1", "sess-"+tenant
			l.TS, l.BlockID, l.Seq = ts, block, uint32(i)
			l.ExpiresAt = now.Add(24 * time.Hour)
			l.IngestedAt = now
			if l.Level == "" {
				l.Level = LevelInfo
			}
			rows = append(rows, l)
		}
	}
	for i := 0; i < 30; i++ {
		ts := now.Add(-time.Duration(30-i) * time.Minute)
		code := int32(0)
		stderr := Row{Stream: StreamStdout, Source: SourceExec, Line: fmt.Sprintf("ok %d", i)}
		if i%5 == 0 {
			code = 1
			stderr = Row{Stream: StreamStderr, Source: SourceExec, Line: fmt.Sprintf("connection timeout %d", i), Level: LevelError}
		}
		cmd := fmt.Sprintf("run step-%02d", i)
		add("t1", ts, fmt.Sprintf("blk-%02d", i),
			Row{Stream: StreamSystem, Source: SourceExec, Command: cmd, ExitCode: exit(code), Line: "$ " + cmd},
			func() Row { r := stderr; r.Command = cmd; r.ExitCode = exit(code); return r }(),
			Row{Stream: StreamExit, Source: SourceExec, Command: cmd, ExitCode: exit(code), Line: fmt.Sprintf("exit_code=%d duration_ms=5", code)},
		)
	}
	add("t1", now.Add(-45*time.Minute), "evt-1", Row{Stream: StreamSystem, Source: SourceLifecycle, Line: "Sandbox created"})
	// Expired row: must never be returned even before TTL merges it away.
	expired := Row{TenantID: "t1", SandboxID: "sb1", TS: now.Add(-50 * time.Minute), BlockID: "old", Stream: StreamSystem, Source: SourceLifecycle, Level: LevelInfo, Line: "expired", ExpiresAt: now.Add(-time.Minute), IngestedAt: now}
	rows = append(rows, expired)
	// Foreign tenant, same sandbox id.
	add("other", now.Add(-10*time.Minute), "foreign", Row{Stream: StreamStdout, Source: SourceExec, Command: "secret", Line: "other tenant's output"})
	// Matching block ids in another scope must not qualify a local block.
	add("external", now.Add(-10*time.Minute), "blk-01", Row{Stream: StreamStdout, Line: "other scope sentinel"})
	add("t1", now.Add(-10*time.Minute), "blk-01", Row{Stream: StreamStdout, Line: "other scope sentinel"})
	rows[len(rows)-1].SandboxID = "sb2"

	if err := store.Insert(context.Background(), rows); err != nil {
		t.Fatalf("insert: %v", err)
	}
}

func exerciseStore(t *testing.T, store Store, now time.Time) {
	ctx := context.Background()
	seed(t, store, now)

	t.Run("unscoped query refused", func(t *testing.T) {
		if _, err := store.Query(ctx, Query{SandboxID: "sb1"}); err != ErrUnscoped {
			t.Fatalf("err = %v, want ErrUnscoped", err)
		}
	})

	t.Run("foreign tenant sees nothing of t1 and vice versa", func(t *testing.T) {
		p, err := store.Query(ctx, Query{TenantID: "other", SandboxID: "sb1", Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Rows) != 1 || p.Rows[0].Line != "other tenant's output" {
			t.Fatalf("other tenant got %d rows: %+v", len(p.Rows), p.Rows)
		}
		p, err = store.Query(ctx, Query{TenantID: "nobody", SandboxID: "sb1", Limit: 1000})
		if err != nil || len(p.Rows) != 0 {
			t.Fatalf("unknown tenant got rows=%d err=%v", len(p.Rows), err)
		}
		all, err := store.Query(ctx, Query{TenantID: "t1", SandboxID: "sb1", Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range all.Rows {
			if r.BlockID == "foreign" || r.Line == "expired" {
				t.Fatalf("t1 saw a row it must not: %+v", r)
			}
		}
		if len(all.Rows) != 91 {
			t.Fatalf("t1 rows = %d, want 91", len(all.Rows))
		}
	})

	t.Run("block filter stays inside the requested tenant and sandbox", func(t *testing.T) {
		p, err := store.Query(ctx, Query{
			TenantID: "t1", SandboxID: "sb1",
			Filter: Filter{{{Field: "text", Op: "contains", Value: "other scope sentinel"}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Rows) != 0 {
			t.Fatalf("foreign matches qualified a local block: %+v", p.Rows)
		}
	})

	t.Run("older paging walks everything once, newest first", func(t *testing.T) {
		var seen []Row
		var cur *Cursor
		for page := 0; page < 20; page++ {
			p, err := store.Query(ctx, Query{TenantID: "t1", SandboxID: "sb1", Limit: 7, Cursor: cur})
			if err != nil {
				t.Fatal(err)
			}
			seen = append(seen, p.Rows...)
			if !p.HasMore {
				break
			}
			cur = p.NextCursor
		}
		if len(seen) != 91 {
			t.Fatalf("paged %d rows, want 91", len(seen))
		}
		keys := map[string]bool{}
		for i, r := range seen {
			k := fmt.Sprintf("%s/%d", r.BlockID, r.Seq)
			if keys[k] {
				t.Fatalf("duplicate row %s", k)
			}
			keys[k] = true
			if i > 0 && less(CursorOf(seen[i-1]), CursorOf(r)) {
				t.Fatalf("not newest first at %d", i)
			}
		}
	})

	t.Run("newer paging from a cursor", func(t *testing.T) {
		first, err := store.Query(ctx, Query{TenantID: "t1", SandboxID: "sb1", Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		// Going newer from the oldest of the newest three returns the two above it.
		p, err := store.Query(ctx, Query{TenantID: "t1", SandboxID: "sb1", Direction: Newer, Cursor: first.NextCursor, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Rows) != 2 || p.HasMore {
			t.Fatalf("newer page = %d rows (more=%v), want 2", len(p.Rows), p.HasMore)
		}
	})

	t.Run("time range and plan clamp", func(t *testing.T) {
		p, err := store.Query(ctx, Query{TenantID: "t1", SandboxID: "sb1", From: now.Add(-10 * time.Minute), To: now.Add(-5*time.Minute - time.Second), Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		// steps 20..24 start at -10m..-6m
		if len(p.Rows) != 15 {
			t.Fatalf("range rows = %d, want 15", len(p.Rows))
		}
		p, err = store.Query(ctx, Query{TenantID: "t1", SandboxID: "sb1", From: now.Add(-time.Hour), NotBefore: now.Add(-3 * time.Minute), Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Rows) != 9 {
			t.Fatalf("clamped rows = %d, want 9 (last three blocks)", len(p.Rows))
		}
	})

	t.Run("filters select whole blocks", func(t *testing.T) {
		cases := []struct {
			name   string
			filter Filter
			blocks int
		}{
			{"failed exit", Filter{{{Field: "exit_code", Op: ">", Value: "0"}}}, 6},
			{"stderr", Filter{{{Field: "stream", Op: "=", Value: "STDERR"}}}, 6},
			{"text", Filter{{{Field: "text", Op: "contains", Value: "TIMEOUT 2"}}}, 2},
			{"negated text", Filter{{{Field: "source", Op: "=", Value: "exec"}, {Field: "text", Op: "not_contains", Value: "timeout"}}}, 24},
			{"or", Filter{{{Field: "command", Op: "=", Value: "run step-01"}}, {{Field: "source", Op: "=", Value: "lifecycle"}}}, 2},
			{"level", Filter{{{Field: "level", Op: "=", Value: "error"}}}, 6},
			{"command contains", Filter{{{Field: "command", Op: "contains", Value: "STEP-2"}}}, 10},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				p, err := store.Query(ctx, Query{TenantID: "t1", SandboxID: "sb1", Filter: tc.filter, Limit: 1000})
				if err != nil {
					t.Fatal(err)
				}
				blocks := map[string]int{}
				for _, r := range p.Rows {
					blocks[r.BlockID]++
				}
				if len(blocks) != tc.blocks {
					t.Fatalf("blocks = %d, want %d", len(blocks), tc.blocks)
				}
				for id, n := range blocks {
					if strings.HasPrefix(id, "blk-") && n != 3 {
						t.Fatalf("block %s came back partial (%d rows)", id, n)
					}
				}
			})
		}
	})

	t.Run("bad filters rejected", func(t *testing.T) {
		for _, f := range []Filter{
			{{{Field: "tenant_id", Op: "=", Value: "x"}}},
			{{{Field: "exit_code", Op: "=", Value: "abc"}}},
			{{{Field: "stream", Op: ">", Value: "a"}}},
			{{}},
		} {
			if _, err := store.Query(ctx, Query{TenantID: "t1", SandboxID: "sb1", Filter: f}); err == nil {
				t.Fatalf("filter %+v accepted", f)
			}
		}
	})
}

func TestMemStore(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	exerciseStore(t, &MemStore{Now: func() time.Time { return now }}, now)
}

// TestClickHouseStore runs the same contract against a real ClickHouse, using
// the migration as the schema. Set EVS_TEST_CLICKHOUSE_DSN to run it, e.g.
// clickhouse://default:test@localhost:19000/default
func TestClickHouseStore(t *testing.T) {
	dsn := os.Getenv("EVS_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("EVS_TEST_CLICKHOUSE_DSN not set")
	}
	opts, err := clickhouse.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	db := fmt.Sprintf("sandbox_logs_test_%d", time.Now().UnixNano())
	if err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(context.Background(), "DROP DATABASE "+db); _ = admin.Close() })
	opts.Auth.Database = db
	conn, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ddl, err := os.ReadFile("../../database/migrations/sql/clickhouse/sandbox_logs_20261206120000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(ctx, string(ddl)); err != nil {
		t.Fatalf("migration: %v", err)
	}
	// ClickHouse compares against its own now(); keep test rows in the past.
	exerciseStore(t, NewClickHouseStore(conn), time.Now().UTC().Add(-2*time.Second))
}

func TestCursorRoundTrip(t *testing.T) {
	c := Cursor{TS: time.Unix(0, 1765000000123456789).UTC(), BlockID: "b", Seq: 7}
	got, err := DecodeCursor(c.Encode())
	if err != nil || !got.TS.Equal(c.TS) || got.BlockID != "b" || got.Seq != 7 {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
	if _, err := DecodeCursor("not-a-cursor!"); err == nil {
		t.Fatal("garbage cursor accepted")
	}
}
