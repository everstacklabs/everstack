package loghistory_test

import (
	"context"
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
			logtest.Line{Tenant: "inst-a", Sandbox: "m1", TS: at(15), Ingested: now.Add(-5 * time.Second), Text: "live new"},
			logtest.Line{Tenant: "inst-b", Sandbox: "m1", TS: at(15), Ingested: now.Add(-5 * time.Second), Text: "live foreign"},
		)
		live := q
		live.Since, live.Through = now.Add(-30*time.Second), now
		page, err := store.QueryScope(ctx, live)
		require.NoError(t, err)
		require.Equal(t, []string{"live new"}, lineTexts(page))
	})

	t.Run("bound values never enter the SQL text", func(t *testing.T) {
		hostile := []loghistory.ScopeWindow{{SandboxID: "m1') OR 1=1 --", Tenants: []string{"inst-a' OR '1'='1"}, From: at(0), To: at(20)}}
		page, err := store.QueryScope(ctx, loghistory.ScopeQuery{Windows: hostile, From: at(0), To: at(59), Search: "' OR 1=1"})
		require.NoError(t, err)
		require.Empty(t, page.Rows)
	})

	require.True(t, slices.IsSortedFunc(page.Rows, func(a, b loghistory.ScopeLine) int { return b.TS.Compare(a.TS) }))
}
