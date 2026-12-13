package sandbox

import (
	"bytes"
	"strings"

	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

const (
	// processLogChunk is the most one guest read returns.
	processLogChunk = 64 << 10
	// processLogLineMax cuts an unfinished line that keeps growing. The rest
	// of that line is skipped, so a secret is never split across two lines.
	processLogLineMax = 16 << 10
	processLogOmitted = "[more output not kept]"
)

// processLogReader turns a process session's guest log, read at growing
// offsets while the command runs, into whole lines for history. It keeps
// the completion-time cap: at most processHistoryReadLimit bytes of output
// in total, then one marker. Lines pass through one Redactor so a PEM block
// split between reads is still caught.
type processLogReader struct {
	// offset is how many bytes of the guest file were consumed.
	offset int64
	kept   int
	line   []byte
	// skipping discards the rest of a line that was already cut.
	skipping bool
	full     bool
	red      loghistory.Redactor
}

// done reports whether the cap was reached: nothing more will be kept, so
// the guest file need not be read again.
func (r *processLogReader) done() bool { return r.full }

// feed consumes bytes read at r.offset and returns the complete lines they
// finish, newline terminated.
func (r *processLogReader) feed(chunk []byte) string {
	r.offset += int64(len(chunk))
	if r.full {
		return ""
	}
	var out strings.Builder
	for len(chunk) > 0 {
		i := bytes.IndexByte(chunk, '\n')
		if i < 0 {
			if !r.skipping {
				r.line = append(r.line, chunk...)
				if len(r.line) > processLogLineMax {
					r.emit(&out, r.line[:processLogLineMax])
					r.line = r.line[:0]
					r.skipping = true
				}
			}
			break
		}
		if r.skipping {
			r.skipping = false
		} else {
			r.line = append(r.line, chunk[:i]...)
			r.emit(&out, r.line)
		}
		r.line = r.line[:0]
		chunk = chunk[i+1:]
		if r.full {
			break
		}
	}
	return out.String()
}

// finish returns the unfinished last line once the command has exited.
func (r *processLogReader) finish() string {
	if r.full || r.skipping || len(r.line) == 0 {
		return ""
	}
	var out strings.Builder
	r.emit(&out, r.line)
	r.line = r.line[:0]
	return out.String()
}

func (r *processLogReader) emit(out *strings.Builder, raw []byte) {
	if r.full {
		return
	}
	// Count raw lines and their newlines against the cap, as the
	// completion-time read did; the marker follows the last whole line.
	if r.kept+len(raw)+1 > processHistoryReadLimit {
		r.full = true
		out.WriteString(processLogOmitted + "\n")
		r.line = r.line[:0]
		return
	}
	r.kept += len(raw) + 1
	line := strings.ToValidUTF8(strings.TrimSuffix(string(raw), "\r"), "�")
	out.WriteString(r.red.Line(line))
	out.WriteByte('\n')
}
