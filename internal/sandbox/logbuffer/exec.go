package logbuffer

import (
	"fmt"
	"strings"
	"time"
)

// StreamExit is the stream of the entry that closes an exec block. Its line
// is machine-readable key=value pairs, for example
//
//	exit_code=1 duration_ms=2310
//	exit_code=-1 duration_ms=30000 timed_out=true
//
// so the Logs tab can show the exit code and duration on the command's row,
// and stays readable in `evs sandbox logs`.
const StreamExit = "exit"

// ExecResult is what an exec block records.
type ExecResult struct {
	Start      time.Time
	Command    []string
	Stdout     string
	Stderr     string
	ExitCode   int
	DurationMs int64
	TimedOut   bool
}

// ExecEntries renders one exec as a block: the command ("$ ..." on the
// system stream, stamped when it started), its stdout and stderr lines, and an
// exit entry. Append it with AppendAll so concurrent execs don't interleave.
func ExecEntries(r ExecResult) []Entry {
	end := r.Start.Add(time.Duration(r.DurationMs) * time.Millisecond)
	out := []Entry{{Timestamp: r.Start, Stream: "system", Line: "$ " + strings.Join(r.Command, " ")}}
	for _, s := range []struct{ stream, text string }{{"stdout", r.Stdout}, {"stderr", r.Stderr}} {
		if t := strings.TrimRight(s.text, "\n"); t != "" {
			for _, line := range strings.Split(t, "\n") {
				out = append(out, Entry{Timestamp: end, Stream: s.stream, Line: line})
			}
		}
	}
	exit := fmt.Sprintf("exit_code=%d duration_ms=%d", r.ExitCode, r.DurationMs)
	if r.TimedOut {
		exit += " timed_out=true"
	}
	return append(out, Entry{Timestamp: end, Stream: StreamExit, Line: exit})
}
