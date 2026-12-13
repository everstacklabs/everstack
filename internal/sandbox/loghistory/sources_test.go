package loghistory

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRecorderExecSourceDefaultsAndOverrides(t *testing.T) {
	store := &MemStore{}
	r := newTestRecorder(t, store, Options{})
	r.RecordExec(ExecBlock{TenantID: "t1", SandboxID: "sb1", Command: "ls", Stdout: "a\n"})
	r.RecordExec(ExecBlock{TenantID: "t1", SandboxID: "sb1", Command: "[cron nightly] sh -c x", Source: SourceAutomation})
	r.Close()
	bySource := map[string]int{}
	for _, row := range store.Rows() {
		bySource[row.Source]++
	}
	if bySource[SourceExec] != 3 || bySource[SourceAutomation] != 2 {
		t.Fatalf("sources = %v, want 3 exec rows and 2 automation rows", bySource)
	}
}

func TestRecorderBlockParts(t *testing.T) {
	store := &MemStore{}
	start := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	r := newTestRecorder(t, store, Options{})
	block := func(index uint32, final bool, at time.Time, out string) ExecBlock {
		return ExecBlock{
			TenantID: "t1", SandboxID: "sb1", SessionID: "s1", Start: at, Command: "npm run dev",
			Stdout: out, Source: SourceProcess, ExitCode: 3, DurationMs: 9,
			Part: &BlockPart{BlockID: "blk", Index: index, Final: final},
		}
	}
	r.RecordExec(block(0, false, start, "one\n"))
	r.RecordExec(block(1, false, start.Add(time.Second), "")) // empty middle part: nothing
	r.RecordExec(block(2, false, start.Add(2*time.Second), "two\n"))
	r.RecordExec(block(3, true, start.Add(3*time.Second), "three\n"))
	r.RecordExec(block(MaxBlockParts, true, start, "dropped\n")) // out of range
	r.Close()

	rows := store.Rows()
	type want struct {
		seq    uint32
		stream string
		line   string
		exit   bool
	}
	expect := map[uint32]want{
		0:         {0, StreamSystem, "$ npm run dev", false},
		1:         {1, StreamStdout, "one", false},
		2 << 16:   {2 << 16, StreamStdout, "two", false},
		3 << 16:   {3 << 16, StreamStdout, "three", true},
		3<<16 + 1: {3<<16 + 1, StreamExit, "exit_code=3 duration_ms=9", true},
	}
	if len(rows) != len(expect) {
		t.Fatalf("got %d rows, want %d: %+v", len(rows), len(expect), rows)
	}
	for _, row := range rows {
		w, ok := expect[row.Seq]
		if !ok {
			t.Fatalf("unexpected seq %d: %+v", row.Seq, row)
		}
		if row.BlockID != "blk" || row.Source != SourceProcess || row.Stream != w.stream || row.Line != w.line {
			t.Fatalf("row %d = %+v, want %+v", row.Seq, row, w)
		}
		if (row.ExitCode != nil) != w.exit {
			t.Fatalf("row %d exit code presence = %v, want %v", row.Seq, row.ExitCode != nil, w.exit)
		}
	}
	if r.Stats().BlocksDropped != 1 {
		t.Fatalf("blocks dropped = %d, want 1 (part index out of range)", r.Stats().BlocksDropped)
	}
}

func TestRecorderLines(t *testing.T) {
	store := &MemStore{}
	at := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	r := newTestRecorder(t, store, Options{
		RetentionDays: func(context.Context, string) (int, bool) { return 1, true },
		BlockMaxLines: 3,
	})
	r.RecordLines(LineBatch{
		TenantID: "t1", SandboxID: "sb1", SessionID: "s1", Source: SourceApp, Command: "release k",
		Lines: []OutputLine{
			{At: at, Stream: StreamStdout, Text: "listening on :3000\n"},
			{At: at.Add(time.Millisecond), Stream: StreamStderr, Text: "token=supersecretvalue123"},
			{At: at.Add(2 * time.Millisecond), Stream: "bogus", Text: "-----BEGIN " + "PRIVATE KEY-----"},
			{At: at.Add(3 * time.Millisecond), Stream: StreamStdout, Text: "over the line cap"},
		},
	})
	r.RecordLines(LineBatch{TenantID: "", SandboxID: "sb1", Lines: []OutputLine{{Text: "unscoped"}}})
	r.Close()

	rows := store.Rows()
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3 (line cap): %+v", len(rows), rows)
	}
	blocks := map[string]bool{}
	for i, row := range rows {
		blocks[row.BlockID] = true
		if row.Source != SourceApp || row.Command != "release k" || row.TenantID != "t1" || row.Seq != 0 {
			t.Fatalf("row %d scope wrong: %+v", i, row)
		}
		if !row.ExpiresAt.Equal(row.TS.Add(24 * time.Hour)) {
			t.Fatalf("row %d expiry %v, want ts+1d", i, row.ExpiresAt)
		}
	}
	if len(blocks) != 3 {
		t.Fatalf("each line must be its own block, got %d blocks", len(blocks))
	}
	if rows[0].Line != "listening on :3000" || rows[0].Level != LevelInfo {
		t.Fatalf("row 0 = %+v", rows[0])
	}
	if rows[1].Stream != StreamStderr || rows[1].Level != LevelError || strings.Contains(rows[1].Line, "supersecret") {
		t.Fatalf("row 1 not redacted or not stderr: %+v", rows[1])
	}
	if rows[2].Stream != StreamStdout || rows[2].Line != Redacted {
		t.Fatalf("row 2 = %+v, want a redacted stdout row", rows[2])
	}
	if got := r.Stats().RowsDropped; got != 1 {
		t.Fatalf("rows dropped = %d, want 1", got)
	}
}

func TestRecorderLinesBudget(t *testing.T) {
	store := &MemStore{}
	r := newTestRecorder(t, store, Options{SandboxBytesPerMinute: 10})
	r.RecordLines(LineBatch{TenantID: "t1", SandboxID: "sb1", Source: SourceApp, Lines: []OutputLine{
		{Stream: StreamStdout, Text: "this line is longer than ten bytes"},
		{Stream: StreamStdout, Text: "and so is this one"},
	}})
	r.Close()
	rows := store.Rows()
	if len(rows) != 1 || rows[0].Line != msgBudgetExceeded || rows[0].Stream != StreamSystem {
		t.Fatalf("rows = %+v, want one budget row", rows)
	}
}

// The source filter is a keyword column predicate with a bound value, so the
// new sources need no server change. This pins that down.
func TestFilterAcceptsNewSources(t *testing.T) {
	now := time.Now().UTC()
	store := &MemStore{Now: func() time.Time { return now }}
	var rows []Row
	for i, source := range []string{SourceApp, SourceProcess, SourceAutomation, SourceExec} {
		rows = append(rows, Row{
			TenantID: "t1", SandboxID: "sb1", TS: now.Add(-time.Duration(i+1) * time.Minute),
			BlockID: source, Stream: StreamStdout, Source: source, Level: LevelInfo, Line: source,
			ExpiresAt: now.Add(time.Hour),
		})
	}
	if err := store.Insert(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	filter := Filter{
		{{Field: "source", Op: "=", Value: "App"}},
		{{Field: "source", Op: "=", Value: "process"}},
		{{Field: "source", Op: "=", Value: "automation"}},
	}
	if err := filter.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	page, err := store.Query(context.Background(), Query{TenantID: "t1", SandboxID: "sb1", Filter: filter, Direction: Newer})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, row := range page.Rows {
		got[row.Source] = true
	}
	if len(page.Rows) != 3 || !got[SourceApp] || !got[SourceProcess] || !got[SourceAutomation] {
		t.Fatalf("rows = %+v, want the app, process and automation rows", page.Rows)
	}
	params := map[string]string{}
	sql, err := filter.havingSQL(params)
	if err != nil || !strings.Contains(sql, "source = unhex(") {
		t.Fatalf("having = %q, %v", sql, err)
	}
}
