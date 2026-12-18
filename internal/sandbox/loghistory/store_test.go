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

	t.Run("filtered paging qualifies the full cursor block", func(t *testing.T) {
		for _, direction := range []Direction{Older, Newer} {
			var cursor *Cursor
			var rows []Row
			for i := 0; i < 18; i++ {
				p, err := store.Query(ctx, Query{
					TenantID: "t1", SandboxID: "sb1", Direction: direction, Cursor: cursor, Limit: 1,
					Filter: Filter{{{Field: "text", Op: "contains", Value: "timeout"}}},
				})
				if err != nil {
					t.Fatal(err)
				}
				rows = append(rows, p.Rows...)
				cursor = p.NextCursor
				if !p.HasMore {
					break
				}
			}
			if len(rows) != 18 {
				t.Fatalf("%s returned %d rows, want 18", direction, len(rows))
			}
			for i, row := range rows {
				want := i % 3
				if direction == Older {
					want = 2 - want
				}
				if int(row.Seq) != want {
					t.Fatalf("%s row %d has sequence %d, want %d", direction, i, row.Seq, want)
				}
			}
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
	store := NewClickHouseStore(conn)
	if ready, err := store.SchemaReady(ctx); err != nil || ready {
		t.Fatalf("before migration: ready=%v, err=%v", ready, err)
	}
	ddl, err := os.ReadFile("../../database/migrations/sql/clickhouse/sandbox_logs_20261206120000/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(ctx, string(ddl)); err != nil {
		t.Fatalf("migration: %v", err)
	}
	if ready, err := store.SchemaReady(ctx); err != nil || !ready {
		t.Fatalf("after migration: ready=%v, err=%v", ready, err)
	}
	// ClickHouse compares against its own now(); keep test rows in the past.
	exerciseStore(t, store, time.Now().UTC().Add(-2*time.Second))

	t.Run("Build plan window over one million rows", func(t *testing.T) {
		now := time.Now().UTC().Truncate(time.Second)
		from := now.Add(-30 * 24 * time.Hour)
		// Create fixed-size blocks over the entire window. The matching
		// block is close to the oldest edge, so the filtered query scans
		// most of the window before finding it.
		const count = 1_200_000
		if err := conn.Exec(ctx, `INSERT INTO sandbox_logs
			(tenant_id, sandbox_id, ts, block_id, seq, stream, source, level, line, ingested_at, expires_at)
			SELECT 'large-tenant', 'large-sandbox',
				fromUnixTimestamp64Nano(?) + toIntervalSecond(intDiv(number, 3) * 6),
				toString(intDiv(number, 3)), number % 3, 'stdout', 'exec', 'info',
				if(number = 13, 'rare sentinel', concat('routine output ', toString(number), repeat('x', 120))),
				now(), now() + INTERVAL 1 DAY FROM numbers(?)`, from.UnixNano(), count); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name      string
			direction Direction
			cursor    *Cursor
			term      string
			first     string
			rows      int
			more      bool
		}{
			{name: "older preset", direction: Older, first: "399999", rows: 3, more: true},
			{name: "load older", direction: Older, cursor: &Cursor{TS: from.Add(399999 * 6 * time.Second), BlockID: "399999"}, first: "399998", rows: 3, more: true},
			{name: "newer", direction: Newer, cursor: &Cursor{TS: from, BlockID: "0", Seq: 2}, first: "1", rows: 3, more: true},
			{name: "filtered", direction: Older, term: "rare sentinel", first: "4", rows: 3},
			{name: "no match", direction: Newer, term: "absent sentinel"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				q := Query{TenantID: "large-tenant", SandboxID: "large-sandbox", From: from, To: now,
					Direction: tc.direction, Cursor: tc.cursor, Limit: 3}
				if tc.term != "" {
					q.Filter = Filter{{{Field: "text", Op: "contains", Value: tc.term}}}
				}
				start := time.Now()
				page, err := store.Query(ctx, q)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("queried the 1.2M-row fixture in %s", time.Since(start).Round(time.Millisecond))
				if len(page.Rows) != tc.rows || page.HasMore != tc.more ||
					(tc.rows > 0 && page.Rows[0].BlockID != tc.first) {
					t.Fatalf("unexpected page: %+v", page)
				}
			})
		}
	})

	t.Run("search terms stay out of query log", func(t *testing.T) {
		id := fmt.Sprintf("sandbox-history-privacy-%d", time.Now().UnixNano())
		secret := id + "-synthetic-secret"
		positiveControl := clickhouse.Context(ctx, clickhouse.WithQueryID(id+"-control"),
			clickhouse.WithSettings(clickhouse.Settings{"log_queries": 1}))
		if err := conn.Exec(positiveControl, "SELECT 1"); err != nil {
			t.Fatal(err)
		}
		queryCtx := clickhouse.Context(ctx, clickhouse.WithQueryID(id))
		term := secret + " 'quote' \\backslash \t\t ☃"
		now := time.Now().UTC().Add(-time.Second)
		if err := store.Insert(ctx, []Row{{
			TenantID: "t1", SandboxID: "bind-test", BlockID: "bind-block", TS: now,
			IngestedAt: now, ExpiresAt: now.Add(time.Hour), Line: "prefix " + term + " suffix",
		}}); err != nil {
			t.Fatal(err)
		}
		page, err := store.Query(queryCtx, Query{
			TenantID: "t1", SandboxID: "bind-test", Limit: 1,
			Filter: Filter{{{Field: "text", Op: "contains", Value: term}}},
		})
		if err != nil || len(page.Rows) != 1 {
			t.Fatalf("bound term did not match: page=%v err=%v", page, err)
		}
		if err := admin.Exec(ctx, "SYSTEM FLUSH LOGS"); err != nil {
			t.Fatal(err)
		}
		var controls, queries, leaks uint64
		if err := admin.QueryRow(ctx, `SELECT countIf(query_id = ?), countIf(query_id = ?),
				countIf(query_id = ? AND position(query, ?) > 0)
			FROM system.query_log WHERE query_id IN (?, ?)`,
			id+"-control", id, id, secret, id+"-control", id).Scan(&controls, &queries, &leaks); err != nil {
			t.Fatal(err)
		}
		if controls == 0 {
			t.Fatal("control query missing from system.query_log")
		}
		if leaks > 0 || queries > 0 {
			t.Errorf("history query logged %d entries with %d synthetic search term leaks", queries, leaks)
		}
	})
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

func TestHistoryDefaultWindowAndPredicateCap(t *testing.T) {
	now := time.Now().UTC()
	s := &MemStore{Now: func() time.Time { return now }}
	ctx := context.Background()
	if err := s.Insert(ctx, []Row{{
		TenantID: "tenant", SandboxID: "sandbox", BlockID: "two-days-old",
		TS: now.Add(-48 * time.Hour), ExpiresAt: now.Add(time.Hour),
	}}); err != nil {
		t.Fatal(err)
	}
	q := Query{TenantID: "tenant", SandboxID: "sandbox", Limit: 1, NotBefore: now.AddDate(0, 0, -30)}
	t.Run("default is bounded and explicit history remains available", func(t *testing.T) {
		p, err := s.Query(ctx, q)
		if err != nil || len(p.Rows) != 0 {
			t.Fatalf("default page = %+v, err=%v", p, err)
		}
		q := q
		q.From = now.Add(-72 * time.Hour)
		p, err = s.Query(ctx, q)
		if err != nil || len(p.Rows) != 1 {
			t.Fatalf("explicit page = %+v, err=%v", p, err)
		}
	})
	t.Run("seventeen terms across groups are rejected at limit one", func(t *testing.T) {
		q := q
		q.Filter = Filter{make([]Clause, 9), make([]Clause, 8)}
		for _, group := range q.Filter {
			for i := range group {
				group[i] = Clause{Field: "text", Op: "contains", Value: "needle"}
			}
		}
		if _, err := s.Query(ctx, q); err == nil {
			t.Fatal("query accepted 17 filter terms")
		}
	})
}

func TestHistoryCursorNarrowsScanRange(t *testing.T) {
	now := time.Now().UTC()
	from := now.Add(-30 * 24 * time.Hour)
	cursor := &Cursor{TS: now.Add(-2 * time.Hour), BlockID: "block", Seq: 10}
	for _, tc := range []struct {
		direction Direction
		from, to  time.Time
	}{
		{Older, from, cursor.TS},
		{Newer, cursor.TS, now},
	} {
		q, err := normalize(Query{
			TenantID: "tenant", SandboxID: "sandbox", From: from, To: now,
			Direction: tc.direction, Cursor: cursor,
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		if !q.From.Equal(tc.from) || !q.To.Equal(tc.to) || q.Cursor != cursor {
			t.Errorf("%s scan range is [%s, %s], want [%s, %s] with the original keyset cursor",
				tc.direction, q.From, q.To, tc.from, tc.to)
		}
	}
}
