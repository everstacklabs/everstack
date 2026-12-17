package scopes

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// syncBuffer is a log sink the worker goroutine and the test can share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// runOnce runs the worker until its first pass has logged or swept, then
// stops it.
func runOnce(t *testing.T, svc *Service, done func(log string) bool) string {
	t.Helper()
	var buf syncBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		svc.Run(ctx)
	}()
	require.Eventually(t, func() bool { return done(buf.String()) }, 30*time.Second, 50*time.Millisecond)
	cancel()
	<-stopped
	return buf.String()
}

// Code review F2: one tenant-free INFO line per pass, with repairs by
// cause, normal causes apart from drift, skips, failures and the binding
// difference.
func TestReconcilerPassLogLine(t *testing.T) {
	f := newFixture(t, "pass_log")
	f.stack(tenantA, "a")
	f.machine("m", tenantA)
	f.machine("gone", tenantA)
	f.component(tenantA, "ap", "aweb2", "app", "web2")
	// Normal: an open on a machine that is not live, closed by the pass.
	f.exec(`UPDATE sandbox_instances SET destroyed_at=now() WHERE id='gone'`)
	f.place(tenantA, "ap", "aprod", "aweb2", "app", "gone")
	// Drift: an open lost by the trigger.
	f.exec(`ALTER TABLE hosting_placements DISABLE TRIGGER hosting_intervals_placement`)
	f.place(tenantA, "ap", "aprod", "aweb", "app", "m")
	f.exec(`ALTER TABLE hosting_placements ENABLE TRIGGER hosting_intervals_placement`)

	pass, err := f.service(tenantA).Reconcile(t.Context(), tenantA)
	require.NoError(t, err)
	require.Equal(t, map[string]int{CauseCloseUnverified: 1, CauseOpenMissed: 1}, pass.Causes)
	require.Equal(t, 1, pass.Drift())

	f.exec(`ALTER TABLE hosting_placements DISABLE TRIGGER hosting_intervals_placement`)
	f.component(tenantA, "ap", "aweb3", "app", "web3")
	f.machine("k", tenantA)
	f.place(tenantA, "ap", "aprod", "aweb3", "app", "k")
	f.exec(`ALTER TABLE hosting_placements ENABLE TRIGGER hosting_intervals_placement`)
	out := runOnce(t, f.service(tenantA), func(log string) bool { return strings.Contains(log, "reconciler pass") })
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var line string
	for _, l := range lines {
		if strings.Contains(l, "reconciler pass") {
			require.Empty(t, line, "one line per pass")
			line = l
		}
	}
	require.Contains(t, line, "level=INFO")
	for _, want := range []string{"instances=1", "won=1", "repairs_open_missed=1", "repairs_drift=1", "repairs_normal=0",
		"repairs_reopen=0", "repairs_close_unverified=0", "repairs_close_missed=0", "repairs_restrict=0", "repairs_clip_foreign=0",
		"skips=0", "failures=0", "binding_difference=0", "binding_measured=0"} {
		require.Contains(t, line, want)
	}
	for _, secret := range []string{tenantA, "backend-", "aweb3", "\"k\"", "sandbox"} {
		require.NotContains(t, out, secret)
	}
}

// Security L2: the 90 day sweep runs with the scopes switch off, for every
// tenant, and keeps anything newer.
func TestSweepRunsWithSwitchOff(t *testing.T) {
	f := newFixture(t, "sweep_off")
	for _, tenant := range []string{tenantA, tenantB} {
		for _, age := range []string{"100 days", "10 days"} {
			f.exec(`INSERT INTO hosting_placement_intervals(tenant_id,placement_id,project_id,environment_id,component_id,kind,
 resource_id,restricted,valid_from,verified_through,valid_until)
 VALUES($1,gen_random_uuid(),'p','e','c','function','r',false,now()-$2::interval-interval '1 day',
 now()-$2::interval,now()-$2::interval)`, tenant, age)
			f.exec(`INSERT INTO hosting_app_target_intervals(tenant_id,origin_sandbox_id,origin_incarnation,release_id,position,
 sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through,valid_until)
 VALUES($1,'o','i','r',0,gen_random_uuid()::text,'i','t',false,now()-$2::interval-interval '1 day',
 now()-$2::interval,now()-$2::interval)`, tenant, age)
		}
	}
	count := func() int {
		var n int
		require.NoError(t, f.db.Get(&n, `SELECT (SELECT count(*) FROM hosting_placement_intervals)+(SELECT count(*) FROM hosting_app_target_intervals)`))
		return n
	}
	require.Equal(t, 8, count())
	off := New(f.db, nil, nil)
	require.False(t, off.EnabledFor(tenantA))
	runOnce(t, off, func(string) bool { return count() == 4 })
	var old int
	require.NoError(t, f.db.Get(&old, `SELECT count(*) FROM hosting_placement_intervals WHERE valid_until<now()-interval '90 days'`))
	require.Zero(t, old)
	require.Equal(t, uint64(4), off.Stats().Swept)
	// Off, it never reconciles or rolls up.
	var watermarks int
	require.NoError(t, f.db.Get(&watermarks, `SELECT count(*) FROM hosting_series_watermarks`))
	require.Zero(t, watermarks)
}
