package loghistory

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func newTestRecorder(t *testing.T, w Writer, opts Options) *Recorder {
	t.Helper()
	opts.FlushInterval = time.Hour // flushed by Close
	r := NewRecorder(w, opts)
	t.Cleanup(r.Close)
	return r
}

func TestRecorderExecBlock(t *testing.T) {
	store := &MemStore{}
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	r := newTestRecorder(t, store, Options{
		RetentionDays: func(_ context.Context, tenant string) (int, bool) { return 30, true },
	})
	r.RecordExec(ExecBlock{
		TenantID: "t1", SandboxID: "sb1", SessionID: "s1", Start: start,
		Command: "sh -c " + curlHeader("Bearer abcdefghijklmnop") + " x",
		Stdout:  "one\ntwo\n", Stderr: "boom\n", ExitCode: 2, DurationMs: 15,
	})
	r.Close()

	rows := store.Rows()
	if len(rows) != 5 {
		t.Fatalf("want 5 rows ($, 2 stdout, stderr, exit), got %d: %+v", len(rows), rows)
	}
	want := []struct{ stream, line, level string }{
		{StreamSystem, "$ sh -c curl -H 'Authorization: Bearer " + Redacted + "' x", LevelInfo},
		{StreamStdout, "one", LevelInfo},
		{StreamStdout, "two", LevelInfo},
		{StreamStderr, "boom", LevelError},
		{StreamExit, "exit_code=2 duration_ms=15", LevelError},
	}
	for i, w := range want {
		got := rows[i]
		if got.Stream != w.stream || got.Line != w.line || got.Level != w.level {
			t.Fatalf("row %d = %s %q %s, want %s %q %s", i, got.Stream, got.Line, got.Level, w.stream, w.line, w.level)
		}
		if got.TenantID != "t1" || got.SandboxID != "sb1" || got.SessionID != "s1" || got.Source != SourceExec {
			t.Fatalf("row %d scope wrong: %+v", i, got)
		}
		if got.Seq != uint32(i) || got.BlockID != rows[0].BlockID || !got.TS.Equal(start) {
			t.Fatalf("row %d ordering wrong: %+v", i, got)
		}
		if got.ExitCode == nil || *got.ExitCode != 2 {
			t.Fatalf("row %d exit code not denormalized", i)
		}
		if strings.Contains(got.Command, "abcdefghijklmnop") {
			t.Fatalf("secret in command column: %q", got.Command)
		}
		if !got.ExpiresAt.Equal(start.Add(30 * 24 * time.Hour)) {
			t.Fatalf("expiry = %v, want start+30d", got.ExpiresAt)
		}
	}
}

func TestRecorderDropsUnscopedAndRespectsPolicy(t *testing.T) {
	store := &MemStore{}
	r := newTestRecorder(t, store, Options{
		Allowed: func(_ context.Context, tenant string) bool { return tenant != "zdr" },
	})
	r.RecordExec(ExecBlock{SandboxID: "sb1", Command: "ls"})                            // no tenant
	r.RecordExec(ExecBlock{TenantID: "t1", Command: "ls"})                              // no sandbox
	r.RecordExec(ExecBlock{TenantID: "zdr", SandboxID: "sb2", Command: "ls"})           // zero retention
	r.RecordEvent(Event{TenantID: "zdr", SandboxID: "sb2", Message: "Sandbox created"}) // zero retention
	r.RecordEvent(Event{TenantID: "t1", SandboxID: "sb1", Message: "Sandbox created"})  // kept
	r.Close()
	rows := store.Rows()
	if len(rows) != 1 || rows[0].TenantID != "t1" || rows[0].Source != SourceLifecycle {
		t.Fatalf("want only the t1 lifecycle row, got %+v", rows)
	}
	if got := r.Stats().PolicySkipped; got != 2 {
		t.Fatalf("PolicySkipped = %d, want 2", got)
	}
}

func TestRecorderUnknownPlanGetsLongestWindow(t *testing.T) {
	store := &MemStore{}
	start := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	r := newTestRecorder(t, store, Options{
		RetentionDays: func(context.Context, string) (int, bool) { return 0, false },
	})
	r.RecordEvent(Event{TenantID: "t1", SandboxID: "sb1", At: start, Message: "Sandbox ready"})
	r.Close()
	if got := store.Rows()[0].ExpiresAt; !got.Equal(start.Add(90 * 24 * time.Hour)) {
		t.Fatalf("unknown plan expiry = %v, want +90d", got)
	}
}

func TestRecorderCapsBlockAndLine(t *testing.T) {
	store := &MemStore{}
	r := newTestRecorder(t, store, Options{BlockMaxLines: 10, LineMaxBytes: 32})
	output := strings.Repeat("x", 100) + "\n" + strings.Repeat("line\n", 100)
	r.RecordExec(ExecBlock{TenantID: "t1", SandboxID: "sb1", Command: "seq", Stdout: output})
	r.Close()
	rows := store.Rows()
	if len(rows) != 12 || !strings.HasSuffix(rows[1].Line, " [line truncated]") ||
		len(rows[1].Line) != 32 || rows[10].Line != "[more output not kept]" {
		t.Fatalf("caps not applied: %+v", rows)
	}
}

func TestRecorderSandboxBudget(t *testing.T) {
	store := &MemStore{}
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	r := newTestRecorder(t, store, Options{SandboxBytesPerMinute: 100, Now: func() time.Time { return now }})
	r.RecordExec(ExecBlock{TenantID: "t1", SandboxID: "sb1", Command: "a", Stdout: strings.Repeat("y", 80)})
	r.RecordExec(ExecBlock{TenantID: "t1", SandboxID: "sb1", Command: "b", Stdout: strings.Repeat("z", 80)})
	r.RecordExec(ExecBlock{TenantID: "t1", SandboxID: "sb2", Command: "c", Stdout: strings.Repeat("w", 80)})
	r.Close()
	var over int
	for _, row := range store.Rows() {
		if row.Line == msgBudgetExceeded {
			over++
			if row.SandboxID != "sb1" {
				t.Fatalf("budget is per sandbox, sb2 was cut")
			}
		}
	}
	if over != 1 || r.Stats().BudgetHits != 1 {
		t.Fatalf("want exactly one budget hit, got rows=%d stats=%d", over, r.Stats().BudgetHits)
	}
}

type failingWriter struct {
	mu    sync.Mutex
	calls int
}

func (f *failingWriter) Insert(context.Context, []Row) error {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return errors.New("clickhouse: connection refused")
}

func TestRecorderNeverBlocksWhenStoreIsDown(t *testing.T) {
	w := &failingWriter{}
	r := NewRecorder(w, Options{QueueSize: 4, Workers: 1, FlushInterval: time.Hour})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 10000; i++ {
			r.RecordExec(ExecBlock{TenantID: "t1", SandboxID: "sb1", Command: "true"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RecordExec blocked")
	}
	r.Close()
	r.Close()                                                 // idempotent
	r.RecordExec(ExecBlock{TenantID: "t1", SandboxID: "sb1"}) // after close: dropped, no panic
	s := r.Stats()
	if s.FlushErrors == 0 || s.RowsWritten != 0 || s.BlocksDropped == 0 {
		t.Fatalf("unexpected stats with a dead store: %+v", s)
	}
}

type observedBatches struct {
	batches [][]Row
}

func (w *observedBatches) Insert(_ context.Context, rows []Row) error {
	w.batches = append(w.batches, append([]Row(nil), rows...))
	return nil
}

func TestRecorderKeepsBlocksTogetherInBatches(t *testing.T) {
	w := &observedBatches{}
	r := newTestRecorder(t, w, Options{MaxBatch: 5})
	r.RecordExec(ExecBlock{TenantID: "t", SandboxID: "sb", Stdout: "1\n2"})
	r.RecordExec(ExecBlock{TenantID: "t", SandboxID: "sb", Stdout: "1\n2\n3\n4"})
	r.RecordExec(ExecBlock{TenantID: "t", SandboxID: "sb", Stdout: "1\n2"})
	r.Close()

	if len(w.batches) != 3 {
		t.Fatalf("want three batches, got %d", len(w.batches))
	}
	seen := make(map[string]bool)
	for _, batch := range w.batches {
		id := batch[0].BlockID
		if seen[id] {
			t.Fatalf("block %s was split across batches", id)
		}
		seen[id] = true
		for i, row := range batch {
			if row.BlockID != id || row.Seq != uint32(i) {
				t.Fatalf("block changed inside batch on row %d", i)
			}
		}
		if batch[0].Stream != StreamSystem || batch[len(batch)-1].Stream != StreamExit {
			t.Fatal("missing command or exit")
		}
	}
}

func TestRecorderRechecksPolicyBeforeFlush(t *testing.T) {
	store := &MemStore{}
	policyChecks := 0
	r := newTestRecorder(t, store, Options{Workers: 1, Allowed: func(context.Context, string) bool {
		policyChecks++
		return policyChecks == 1
	}})
	r.RecordEvent(Event{TenantID: "t", SandboxID: "sb", Message: "Sandbox ready"})
	r.Close()
	if policyChecks != 2 || r.Stats().PolicySkipped != 1 || len(store.Rows()) != 0 {
		t.Fatalf("policy changed before insert, got %d checks and %+v", policyChecks, r.Stats())
	}
}

type stalledHistoryWriter struct {
	started chan struct{}
	release chan struct{}
}

func (w stalledHistoryWriter) Insert(ctx context.Context, _ []Row) error {
	select {
	case w.started <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-w.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRecorderByteCapIncludesInFlightBatch(t *testing.T) {
	writer := stalledHistoryWriter{make(chan struct{}, 4), make(chan struct{})}
	barrier := make(chan struct{})
	r := NewRecorder(writer, Options{
		MaxBatch: 1, MaxPendingRows: 100, MaxPendingBytes: 1300, Workers: 1,
		Allowed: func(_ context.Context, tenant string) bool {
			if tenant == "barrier" {
				close(barrier)
				return false
			}
			return true
		},
	})
	defer r.Close()
	defer close(writer.release)
	event := Event{TenantID: "tenant", SandboxID: "sandbox", Message: strings.Repeat("x", 400)}
	r.RecordEvent(event)
	select {
	case <-writer.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first event did not reach the writer")
	}
	r.RecordEvent(event)
	r.RecordEvent(Event{TenantID: "barrier", SandboxID: "sandbox"})
	select {
	case <-barrier:
	case <-time.After(2 * time.Second):
		t.Fatal("second event did not finish rendering")
	}
	if s := r.Stats(); s.BlocksDropped != 1 || s.RowsDropped != 1 {
		t.Fatalf("recorder stats = %+v, want one block and row dropped while first row is in flight", s)
	}
}

func TestRecorderStatsExport(t *testing.T) {
	rec := newTestRecorder(t, &failingWriter{}, Options{SandboxBytesPerMinute: 1})
	rec.DropBlock()
	rec.RecordExec(ExecBlock{TenantID: "tenant", SandboxID: "sandbox", Stdout: "over budget"})
	rec.Close()

	registry := prometheus.NewRegistry()
	registry.MustRegister(rec.MetricsCollector())
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	stats := rec.Stats()
	want := map[string]int64{
		"everstack_sandbox_log_history_blocks_dropped_total": stats.BlocksDropped,
		"everstack_sandbox_log_history_rows_dropped_total":   stats.RowsDropped,
		"everstack_sandbox_log_history_budget_hits_total":    stats.BudgetHits,
		"everstack_sandbox_log_history_flush_errors_total":   stats.FlushErrors,
	}
	for _, family := range families {
		name := family.GetName()
		if value, ok := want[name]; ok {
			if value == 0 || family.Metric[0].GetCounter().GetValue() != float64(value) {
				t.Errorf("%s did not export the exercised counter: %v, stats value %d", name, family.Metric, value)
			}
			delete(want, name)
		}
	}
	if len(want) != 0 {
		t.Errorf("metrics missing: %v", want)
	}
}

func TestRecorderUnknownRetentionIsNotCached(t *testing.T) {
	calls := 0
	rec := newTestRecorder(t, &MemStore{}, Options{
		DefaultRetentionDays: 400,
		RetentionDays: func(context.Context, string) (int, bool) {
			calls++
			if calls == 1 {
				return 0, false
			}
			return 30, true
		},
	})
	for i, want := range []int{400, 30, 30} {
		if got := rec.retentionDays("tenant"); got != want {
			t.Errorf("lookup %d used %d days, want %d", i+1, got, want)
		}
	}
	if calls != 2 {
		t.Fatalf("resolver called %d times, want 2", calls)
	}
}
