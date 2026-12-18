package sandbox

import "bytes"

// CappedWriter retains the first limit bytes and discards subsequent bytes.
// Writes always consume the full input so a producer can keep draining output.
// A non-positive limit preserves unlimited capture. Use one writer per stream.
type CappedWriter struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func NewCappedWriter(limit int) *CappedWriter { return &CappedWriter{limit: limit} }

func (w *CappedWriter) Write(p []byte) (int, error) {
	n := len(p)
	if w.limit > 0 && len(p) > w.limit-w.buf.Len() {
		p = p[:w.limit-w.buf.Len()]
		w.truncated = true
	}
	_, _ = w.buf.Write(p)
	return n, nil
}

func (w *CappedWriter) WriteString(s string) (int, error) {
	n := len(s)
	if w.limit > 0 && len(s) > w.limit-w.buf.Len() {
		s = s[:w.limit-w.buf.Len()]
		w.truncated = true
	}
	_, _ = w.buf.WriteString(s)
	return n, nil
}
func (w *CappedWriter) String() string  { return w.buf.String() }
func (w *CappedWriter) Len() int        { return w.buf.Len() }
func (w *CappedWriter) Truncated() bool { return w.truncated }
