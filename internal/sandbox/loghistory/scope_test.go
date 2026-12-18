package loghistory_test

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory/logtest"
	"github.com/stretchr/testify/require"
)

func lineTexts(p loghistory.ScopePage) []string {
	out := []string{}
	for _, l := range p.Rows {
		out = append(out, l.Line)
	}
	return out
}

// An empty visible set never becomes an unscoped query, and malformed
// windows are refused before any SQL runs.
func TestScopeQueryRefusesUnscoped(t *testing.T) {
	store := loghistory.NewClickHouseStore(nil)
	now := time.Now().UTC()
	page, err := store.QueryScope(context.Background(), loghistory.ScopeQuery{From: now.Add(-time.Hour), To: now})
	require.NoError(t, err)
	require.Empty(t, page.Rows)
	counts, err := store.CountScope(context.Background(), loghistory.ScopeQuery{From: now.Add(-time.Hour), To: now})
	require.NoError(t, err)
	require.Zero(t, counts)
	for name, w := range map[string]loghistory.ScopeWindow{
		"no machine":    {Tenants: []string{"t"}, From: now.Add(-time.Hour), To: now},
		"no tenant":     {SandboxID: "m", From: now.Add(-time.Hour), To: now},
		"empty tenant":  {SandboxID: "m", Tenants: []string{""}, From: now.Add(-time.Hour), To: now},
		"three tenants": {SandboxID: "m", Tenants: []string{"a", "b", "c"}, From: now.Add(-time.Hour), To: now},
		"inverted":      {SandboxID: "m", Tenants: []string{"t"}, From: now, To: now.Add(-time.Hour)},
		"zero time":     {SandboxID: "m", Tenants: []string{"t"}},
	} {
		_, err := store.QueryScope(context.Background(), loghistory.ScopeQuery{Windows: []loghistory.ScopeWindow{w}, From: now.Add(-time.Hour), To: now})
		require.ErrorIs(t, err, loghistory.ErrUnscoped, name)
	}
}

func TestScopeQueryClickHouse(t *testing.T) {
	store, conn := logtest.ClickHouse(t)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	logtest.Insert(t, conn,
		// m1 is read under its owner (instance) and backend tenants.
		logtest.Line{Tenant: "inst-a", Sandbox: "m1", TS: at(1), Text: "a app line"},
		logtest.Line{Tenant: "backend-a", Sandbox: "m1", TS: at(2), Text: "a exec line"},
		logtest.Line{Tenant: "backend-a", Sandbox: "m1", TS: at(3), Text: "a error line", Level: "error"},
		logtest.Line{Tenant: "backend-a", Sandbox: "m1", TS: at(4), Text: "a stderr line", Stream: "stderr"},
		// Another tenant's line on the same machine id is never read.
		logtest.Line{Tenant: "inst-b", Sandbox: "m1", TS: at(2), Text: "b foreign line"},
		// Outside the window, shell output and expired rows are never read.
		logtest.Line{Tenant: "inst-a", Sandbox: "m1", TS: at(30), Text: "a after window"},
		logtest.Line{Tenant: "inst-a", Sandbox: "m1", TS: at(5), Text: "a shell source", Source: "shell"},
		logtest.Line{Tenant: "inst-a", Sandbox: "m1", TS: at(6), Text: "a shell stream", Stream: "shell"},
		logtest.Line{Tenant: "inst-a", Sandbox: "m1", TS: at(7), Text: "a expired", Expires: time.Now().UTC().Add(-time.Minute)},
		// m2 has a window only for minutes 10 to 12.
		logtest.Line{Tenant: "inst-a", Sandbox: "m2", TS: at(9), Text: "m2 before"},
		logtest.Line{Tenant: "inst-a", Sandbox: "m2", TS: at(11), Text: "m2 inside"},
		logtest.Line{Tenant: "inst-a", Sandbox: "m2", TS: at(13), Text: "m2 after"},
		// m3 is another tenant's machine with no window at all.
		logtest.Line{Tenant: "inst-a", Sandbox: "m3", TS: at(2), Text: "m3 unlisted"},
	)
	windows := []loghistory.ScopeWindow{
		{SandboxID: "m1", Tenants: []string{"inst-a", "backend-a"}, From: at(0), To: at(20), Levels: 0b0111},
		{SandboxID: "m2", Tenants: []string{"inst-a"}, From: at(10), To: at(12), Levels: 0b0110},
	}
	q := loghistory.ScopeQuery{Windows: windows, From: at(0), To: at(59)}
	page, err := store.QueryScope(ctx, q)
	require.NoError(t, err)
	require.Equal(t, []string{"m2 inside", "a stderr line", "a error line", "a exec line", "a app line"}, lineTexts(page))
	require.False(t, page.More)
	for _, l := range page.Rows {
		require.NotContains(t, l.Line, "secret command")
		require.True(t, strings.HasPrefix(l.ID, l.SandboxID+"."))
	}

	t.Run("filters", func(t *testing.T) {
		errorsOnly := q
		errorsOnly.ErrorsOnly = true
		page, err := store.QueryScope(ctx, errorsOnly)
		require.NoError(t, err)
		require.Equal(t, []string{"a stderr line", "a error line"}, lineTexts(page))
		search := q
		search.Search = "INSIDE"
		page, err = store.QueryScope(ctx, search)
		require.NoError(t, err)
		require.Equal(t, []string{"m2 inside"}, lineTexts(page))
	})

	t.Run("keyset pages", func(t *testing.T) {
		var got []string
		cursor := (*loghistory.ScopeCursor)(nil)
		for range 10 {
			paged := q
			paged.Cursor = cursor
			page, err := store.QueryScope(ctx, paged)
			require.NoError(t, err)
			if len(page.Rows) == 0 {
				break
			}
			got = append(got, page.Rows[0].Line)
			c := page.Rows[0].Cursor()
			cursor = &c
		}
		require.Equal(t, []string{"m2 inside", "a stderr line", "a error line", "a exec line", "a app line"}, got)
	})

	t.Run("counts per level over one read", func(t *testing.T) {
		counts, err := store.CountScope(ctx, q)
		require.NoError(t, err)
		// Level 0 holds m1 only; levels 1 and 2 hold m1 and m2; level 3 none.
		require.Equal(t, [loghistory.ScopeLevels]uint64{4, 5, 5, 0}, counts)
		page, err := store.QueryScope(ctx, loghistory.ScopeQuery{Windows: windows[:1], From: at(0), To: at(59)})
		require.NoError(t, err)
		require.Len(t, page.Rows, int(counts[0]), "the resource count equals its own list")
	})

	t.Run("live by ingestion time", func(t *testing.T) {
		now := time.Now().UTC()
		logtest.Insert(t, conn,
			logtest.Line{Tenant: "inst-a", Sandbox: "m1", TS: at(55), Ingested: now.Add(-5 * time.Second), Text: "live new"},
			logtest.Line{Tenant: "inst-b", Sandbox: "m1", TS: at(55), Ingested: now.Add(-5 * time.Second), Text: "live foreign"},
			// Its ts lags its ingestion by more than ScopeLiveLag: history only.
			logtest.Line{Tenant: "inst-a", Sandbox: "m1", TS: at(15), Ingested: now.Add(-5 * time.Second), Text: "live late"},
		)
		live := q
		live.Windows = []loghistory.ScopeWindow{{SandboxID: "m1", Tenants: []string{"inst-a", "backend-a"}, From: at(0), To: at(59)}}
		live.Since, live.Through = now.Add(-30*time.Second), now
		page, err := store.QueryScope(ctx, live)
		require.NoError(t, err)
		require.Equal(t, []string{"live new"}, lineTexts(page))
		history := live
		history.Since, history.Through = time.Time{}, time.Time{}
		page, err = store.QueryScope(ctx, history)
		require.NoError(t, err)
		require.Contains(t, lineTexts(page), "live late")
	})

	t.Run("live pages by ingestion keyset", func(t *testing.T) {
		now := time.Now().UTC()
		var lines []logtest.Line
		for i := 0; i < 1234; i++ {
			lines = append(lines, logtest.Line{Tenant: "backend-a", Sandbox: "m1", TS: at(56).Add(time.Duration(i) * time.Millisecond),
				Ingested: now.Add(-20 * time.Second).Add(time.Duration(i%300) * time.Millisecond), Block: "burst", Seq: uint32(i), Text: "burst"})
		}
		logtest.Insert(t, conn, lines...)
		live := q
		live.Windows = []loghistory.ScopeWindow{{SandboxID: "m1", Tenants: []string{"backend-a"}, From: at(0), To: at(59)}}
		live.Since, live.Through, live.Search = now.Add(-30*time.Second), now, "burst"
		seen := map[string]bool{}
		for pages := 0; ; pages++ {
			require.Less(t, pages, 10)
			page, err := store.QueryScope(ctx, live)
			require.NoError(t, err)
			for _, l := range page.Rows {
				require.False(t, seen[l.ID], "a line is read once")
				seen[l.ID] = true
			}
			if !page.More {
				break
			}
			c := page.Rows[len(page.Rows)-1].LiveCursor()
			live.LiveAfter = &c
		}
		require.Len(t, seen, 1234)
	})

	t.Run("bound values never enter the SQL text", func(t *testing.T) {
		hostile := []loghistory.ScopeWindow{{SandboxID: "m1') OR 1=1 --", Tenants: []string{"inst-a' OR '1'='1"}, From: at(0), To: at(20)}}
		page, err := store.QueryScope(ctx, loghistory.ScopeQuery{Windows: hostile, From: at(0), To: at(59), Search: "' OR 1=1"})
		require.NoError(t, err)
		require.Empty(t, page.Rows)
	})

	require.True(t, slices.IsSortedFunc(page.Rows, func(a, b loghistory.ScopeLine) int { return b.TS.Compare(a.TS) }))
}

// TestScopeQueryOracle pages through history and counts, then compares both
// with a plain Go filter over the inserted lines: equal timestamps across
// machines and tenants, overlapping windows of one machine, both tenants of
// a pair, and lines outside every window.
func TestScopeQueryOracle(t *testing.T) {
	store, conn := logtest.ClickHouse(t)
	ctx := context.Background()
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	rng := rand.New(rand.NewPCG(7, 11))
	machines := []string{"ma", "mb", "mc", "md"}
	tenants := []string{"inst", "back", "other"}
	var lines []logtest.Line
	for i := 0; i < 6000; i++ {
		ts := base.Add(time.Duration(rng.IntN(100)) * time.Minute)
		lines = append(lines, logtest.Line{Tenant: tenants[rng.IntN(3)], Sandbox: machines[rng.IntN(4)], TS: ts,
			Block: fmt.Sprintf("b%d", rng.IntN(5)), Seq: uint32(i), Text: fmt.Sprintf("line %d", i)})
	}
	logtest.Insert(t, conn, lines...)
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	windows := []loghistory.ScopeWindow{
		{SandboxID: "ma", Tenants: []string{"inst", "back"}, From: at(0), To: at(60), Levels: 0b0101},
		{SandboxID: "ma", Tenants: []string{"inst", "back"}, From: at(40), To: at(90), Levels: 0b0110},
		{SandboxID: "mb", Tenants: []string{"back"}, From: at(10), To: at(30), Levels: 0b0100},
		{SandboxID: "mc", Tenants: []string{"inst"}, From: at(20), To: at(99), Levels: 0b1100},
	}
	from, to := at(5), at(95)
	type key struct {
		ts      time.Time
		machine string
		block   string
		seq     uint32
	}
	var want []key
	var wantCounts [loghistory.ScopeLevels]uint64
	for _, l := range lines {
		if l.TS.Before(from) || l.TS.After(to) {
			continue
		}
		var lv uint8
		for _, w := range windows {
			if w.SandboxID == l.Sandbox && slices.Contains(w.Tenants, l.Tenant) && !l.TS.Before(w.From) && !l.TS.After(w.To) {
				lv |= w.Levels | 0x10
			}
		}
		if lv == 0 {
			continue
		}
		want = append(want, key{l.TS, l.Sandbox, l.Block, l.Seq})
		for i := 0; i < loghistory.ScopeLevels; i++ {
			if lv&(1<<i) != 0 {
				wantCounts[i]++
			}
		}
	}
	slices.SortFunc(want, func(a, b key) int {
		if c := b.ts.Compare(a.ts); c != 0 {
			return c
		}
		if c := strings.Compare(b.machine, a.machine); c != 0 {
			return c
		}
		if c := strings.Compare(b.block, a.block); c != 0 {
			return c
		}
		return cmp.Compare(b.seq, a.seq)
	})
	q := loghistory.ScopeQuery{Windows: windows, From: from, To: to}
	require.Greater(t, len(want), loghistory.ScopePageLimit*2)
	// One query per page, and one query per (tenant, machine) merged in Go.
	for _, batch := range []int{64, 1} {
		restore := loghistory.SetScopeHistoryBatch(batch)
		var got []key
		paged := q
		for pages := 0; ; pages++ {
			require.Less(t, pages, 20)
			page, err := store.QueryScope(ctx, paged)
			require.NoError(t, err)
			for _, l := range page.Rows {
				got = append(got, key{l.TS, l.SandboxID, l.BlockID, l.Seq})
			}
			if !page.More {
				break
			}
			c := page.Rows[len(page.Rows)-1].Cursor()
			paged.Cursor = &c
		}
		restore()
		require.Equal(t, want, got, "batch %d", batch)
	}
	counts, err := store.CountScope(ctx, q)
	require.NoError(t, err)
	require.Equal(t, wantCounts, counts)
}

// At the window caps, with uuid-length ids, a history page, a live poll and a
// count all run: no query-size or AST-size error.
func TestScopeQueryAtCaps(t *testing.T) {
	store, conn := logtest.ClickHouse(t)
	ctx := context.Background()
	now := time.Now().UTC()
	tenant := "11111111-1111-4111-8111-111111111111"
	var windows []loghistory.ScopeWindow
	var lines []logtest.Line
	for i := 0; i < loghistory.ScopeMaxCountWindows; i++ {
		machine := fmt.Sprintf("%08d-2222-4222-8222-222222222222", i)
		windows = append(windows, loghistory.ScopeWindow{SandboxID: machine,
			Tenants: []string{tenant, fmt.Sprintf("%08d-3333-4333-8333-333333333333", i)},
			From:    now.Add(-time.Hour), To: now, Levels: 0b1111})
		if i%100 == 0 {
			lines = append(lines, logtest.Line{Tenant: tenant, Sandbox: machine, TS: now.Add(-time.Minute), Text: "capped"})
		}
	}
	logtest.Insert(t, conn, lines...)
	q := loghistory.ScopeQuery{Windows: windows[:loghistory.ScopeMaxWindows/2], From: now.Add(-time.Hour), To: now}
	page, err := store.QueryScope(ctx, q)
	require.NoError(t, err)
	require.Len(t, page.Rows, 4)
	q.Since, q.Through = now.Add(-time.Minute), now
	_, err = store.QueryScope(ctx, q)
	require.NoError(t, err)
	q = loghistory.ScopeQuery{Windows: windows, From: now.Add(-time.Hour), To: now}
	counts, err := store.CountScope(ctx, q)
	require.NoError(t, err)
	require.Equal(t, [loghistory.ScopeLevels]uint64{40, 40, 40, 40}, counts)
	q.Windows = append(q.Windows, windows[0])
	_, err = store.CountScope(ctx, q)
	require.ErrorIs(t, err, loghistory.ErrUnscoped)
}
