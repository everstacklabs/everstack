package sandbox

import (
	"bytes"
	"io"
	"testing"
)

type auditPipe struct{ bytes.Buffer }

func (*auditPipe) Close() error { return nil }

func TestShellTrafficCountsSuccessfulIOAndClosesOnce(t *testing.T) {
	var calls int
	c := &shellTrafficConn{ReadWriteCloser: new(auditPipe), finished: func(in, out int64) {
		calls++
		if in != 5 || out != 3 {
			t.Errorf("recorded in=%d out=%d", in, out)
		}
	}}
	if _, err := io.WriteString(c, "input"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, make([]byte, 3)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("close records=%d", calls)
	}
}
