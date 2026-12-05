package logbuffer

import (
	"reflect"
	"testing"
	"time"
)

func TestExecEntries(t *testing.T) {
	start := time.Date(2026, 12, 5, 13, 52, 3, 0, time.UTC)
	got := ExecEntries(ExecResult{
		Start:      start,
		Command:    []string{"npm", "test"},
		Stdout:     "> test\n",
		Stderr:     "Error: one\nError: two\n",
		ExitCode:   1,
		DurationMs: 2310,
	})
	end := start // the whole block carries the start time
	want := []Entry{
		{start, "system", "$ npm test"},
		{end, "stdout", "> test"},
		{end, "stderr", "Error: one"},
		{end, "stderr", "Error: two"},
		{end, StreamExit, "exit_code=1 duration_ms=2310"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}

	timedOut := ExecEntries(ExecResult{Start: start, Command: []string{"sleep", "99"}, ExitCode: -1, DurationMs: 30000, TimedOut: true})
	if last := timedOut[len(timedOut)-1].Line; last != "exit_code=-1 duration_ms=30000 timed_out=true" {
		t.Fatalf("timed out exit line = %q", last)
	}
	if len(timedOut) != 2 {
		t.Fatalf("no-output exec should be command + exit, got %d entries", len(timedOut))
	}
}

func TestAppendAllIsContiguous(t *testing.T) {
	b := NewBuffer()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 200; i++ {
			b.Append(Entry{Stream: "other"})
		}
		close(done)
	}()
	for i := 0; i < 50; i++ {
		b.AppendAll([]Entry{{Stream: "a"}, {Stream: "b"}, {Stream: "c"}})
	}
	<-done
	snap := b.Snapshot(0)
	for i, e := range snap {
		if e.Stream == "a" && (i+2 >= len(snap) || snap[i+1].Stream != "b" || snap[i+2].Stream != "c") {
			t.Fatalf("block split at %d", i)
		}
	}
}

// A follower whose channel can't take a whole block still gets the block's
// last entry (an exec's exit), so its row closes in the Logs tab.
func TestAppendAllKeepsLastEntryForFollowers(t *testing.T) {
	b := NewBuffer()
	ch := b.Subscribe()
	block := make([]Entry, 0, 400)
	for i := 0; i < 399; i++ {
		block = append(block, Entry{Stream: "stdout"})
	}
	block = append(block, Entry{Stream: StreamExit})
	b.AppendAll(block)

	var got []Entry
	for len(ch) > 0 {
		got = append(got, <-ch)
	}
	if len(got) != cap(ch) {
		t.Fatalf("follower got %d entries, want a full channel (%d)", len(got), cap(ch))
	}
	if got[len(got)-1].Stream != StreamExit {
		t.Fatalf("last delivered entry is %q, want exit", got[len(got)-1].Stream)
	}
	if n := len(b.Snapshot(0)); n != 400 {
		t.Fatalf("buffer kept %d entries, want all 400", n)
	}
}
