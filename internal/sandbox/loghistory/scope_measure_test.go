package loghistory_test

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory/logtest"
	"github.com/stretchr/testify/require"
)

// TestScopeMeasureRowsRead reports the rows ClickHouse reads for one history
// page, one live poll and one count trail on synthetic data: 2M lines over
// 24h on 10 machines of one tenant. It only runs with EVS_SCOPE_MEASURE=1,
// because it is a measurement, not a check.
func TestScopeMeasureRowsRead(t *testing.T) {
	if os.Getenv("EVS_SCOPE_MEASURE") != "1" {
		t.Skip("set EVS_SCOPE_MEASURE=1")
	}
	store, conn := logtest.ClickHouse(t)
	ctx := context.Background()
	require.NoError(t, conn.Exec(ctx, `INSERT INTO sandbox_logs (tenant_id, sandbox_id, session_id, ts, block_id, seq, stream, source,
 command, exit_code, level, line, ingested_at, expires_at)
 SELECT 'backend-t', concat('sb', toString(number % 10)), 'session',
 now64(9) - toIntervalMicrosecond(intDiv(number, 10) * 432000),
 toString(intDiv(number, 1000)), toUInt32(number % 1000), 'stdout', 'exec', 'cmd', NULL,
 if(number % 97 = 0, 'error', 'info'), concat('line ', toString(number)),
 now64(6) - toIntervalMicrosecond(intDiv(number, 10) * 432000), now() + INTERVAL 1 DAY
 FROM numbers(2000000)`))
	require.NoError(t, conn.Exec(ctx, `OPTIMIZE TABLE sandbox_logs FINAL`))
	now := time.Now().UTC()
	var windows []loghistory.ScopeWindow
	for i := 0; i < 10; i++ {
		windows = append(windows, loghistory.ScopeWindow{SandboxID: fmt.Sprintf("sb%d", i), Tenants: []string{"inst-t", "backend-t"},
			From: now.Add(-24 * time.Hour), To: now, Levels: 1<<uint(i%3) | 4 | 8})
	}
	measure := func(name string, run func(context.Context) error) {
		var rows, bytes atomic.Uint64
		mctx := clickhouse.Context(ctx, clickhouse.WithProgress(func(p *clickhouse.Progress) {
			rows.Add(p.Rows)
			bytes.Add(p.Bytes)
		}))
		start := time.Now()
		require.NoError(t, run(mctx), name)
		t.Logf("%-28s rows read %10d  bytes %12d  %v", name, rows.Load(), bytes.Load(), time.Since(start).Round(time.Millisecond))
	}
	q := loghistory.ScopeQuery{Windows: windows, From: now.Add(-24 * time.Hour), To: now}
	var first loghistory.ScopePage
	measure("history page 1", func(ctx context.Context) error {
		var err error
		first, err = store.QueryScope(ctx, q)
		return err
	})
	require.Len(t, first.Rows, loghistory.ScopePageLimit)
	next := q
	c := first.Rows[len(first.Rows)-1].Cursor()
	next.Cursor = &c
	measure("history page 2", func(ctx context.Context) error { _, err := store.QueryScope(ctx, next); return err })
	search := q
	search.Search = "line 19999"
	measure("history page, search", func(ctx context.Context) error { _, err := store.QueryScope(ctx, search); return err })
	live := q
	live.Since, live.Through = now.Add(-32*time.Second), now
	measure("live poll", func(ctx context.Context) error { _, err := store.QueryScope(ctx, live); return err })
	measure("count trail", func(ctx context.Context) error { _, err := store.CountScope(ctx, q); return err })
	wide := q
	for i := 0; len(wide.Windows) < 400; i++ {
		wide.Windows = append(wide.Windows, loghistory.ScopeWindow{SandboxID: fmt.Sprintf("%08d-2222-4222-8222-222222222222", i),
			Tenants: []string{"inst-t", "backend-t"}, From: now.Add(-24 * time.Hour), To: now, Levels: 15})
	}
	measure("history page, 400 windows", func(ctx context.Context) error { _, err := store.QueryScope(ctx, wide); return err })
	wideLive := wide
	wideLive.Since, wideLive.Through = now.Add(-32*time.Second), now
	measure("live poll, 400 windows", func(ctx context.Context) error { _, err := store.QueryScope(ctx, wideLive); return err })
	measure("count trail, 400 windows", func(ctx context.Context) error { _, err := store.CountScope(ctx, wide); return err })
}
