package sandbox

import (
	"io"
	"strings"
	"testing"
)

func TestCappedWriter(t *testing.T) {
	for _, limit := range []int{0, 1, 4, 8} {
		w := NewCappedWriter(limit)
		for _, part := range []string{"ab", "cd", "efgh"} {
			if n, err := w.Write([]byte(part)); n != len(part) || err != nil {
				t.Fatalf("write = %d, %v", n, err)
			}
		}
		want := "abcdefgh"
		if limit > 0 {
			want = want[:limit]
		}
		if w.String() != want || w.Len() != len(want) || w.Truncated() != (limit > 0 && limit < 8) {
			t.Fatalf("limit %d: got %q truncated=%v", limit, w.String(), w.Truncated())
		}
	}
}

func TestCappedWriterDrainsAfterLimit(t *testing.T) {
	w := NewCappedWriter(16)
	r := strings.NewReader(strings.Repeat("x", 1024*1024))
	n, err := io.Copy(w, r)
	if err != nil || n != 1024*1024 || r.Len() != 0 || w.Len() != 16 || !w.Truncated() {
		t.Fatalf("n=%d err=%v retained=%d", n, err, w.Len())
	}
	if n, err := w.WriteString("discarded"); n != 9 || err != nil || w.Len() != 16 {
		t.Fatal("write after truncation failed")
	}
}
