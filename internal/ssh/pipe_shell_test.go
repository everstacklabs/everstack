package ssh

import (
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// fakeChannel is the client end of an SSH session as an OpenSSH client with
// a terminal behaves: it never sends EOF, so Read blocks until the server
// closes the channel.
type fakeChannel struct {
	mu       sync.Mutex
	closed   chan struct{}
	once     sync.Once
	requests []string
	out      []byte
}

func newFakeChannel() *fakeChannel { return &fakeChannel{closed: make(chan struct{})} }

func (c *fakeChannel) Read([]byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}

func (c *fakeChannel) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.out = append(c.out, p...)
	return len(p), nil
}

func (c *fakeChannel) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (c *fakeChannel) CloseWrite() error { return nil }

func (c *fakeChannel) SendRequest(name string, _ bool, _ []byte) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, name)
	return true, nil
}

func (c *fakeChannel) Stderr() io.ReadWriter { return nil }

var _ ssh.Channel = (*fakeChannel)(nil)

// fakeShell is the sandbox side: output is whatever the test writes to
// outW, and reads end only when the shell is closed.
type fakeShell struct {
	outR   *io.PipeReader
	outW   *io.PipeWriter
	closed atomic.Bool
}

func newFakeShell() *fakeShell {
	r, w := io.Pipe()
	return &fakeShell{outR: r, outW: w}
}

func (s *fakeShell) Read(p []byte) (int, error)  { return s.outR.Read(p) }
func (s *fakeShell) Write(p []byte) (int, error) { return len(p), nil }
func (s *fakeShell) Close() error {
	s.closed.Store(true)
	_ = s.outR.Close()
	return nil
}

func waitClosed(t *testing.T, ch *fakeChannel) {
	t.Helper()
	select {
	case <-ch.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("channel was never closed: the client would hang after exit")
	}
}

func TestPipeShellClosesChannelWhenShellOutputEnds(t *testing.T) {
	ch, sh := newFakeChannel(), newFakeShell()
	done := make(chan struct{})
	go func() { pipeShell(ch, sh, nil, 0); close(done) }()

	_, _ = sh.outW.Write([]byte("[exited]\r\n"))
	_ = sh.outW.Close() // the shell's stream ends

	waitClosed(t, ch)
	<-done
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if string(ch.out) != "[exited]\r\n" {
		t.Fatalf("output = %q", ch.out)
	}
	if len(ch.requests) != 1 || ch.requests[0] != "exit-status" {
		t.Fatalf("requests = %v, want one exit-status", ch.requests)
	}
}

func TestPipeShellClosesWhenSessionIsGoneButStreamStaysOpen(t *testing.T) {
	ch, sh := newFakeChannel(), newFakeShell()
	var gone atomic.Bool
	done := make(chan struct{})
	go func() { pipeShell(ch, sh, gone.Load, 10*time.Millisecond); close(done) }()

	time.Sleep(50 * time.Millisecond)
	select {
	case <-ch.closed:
		t.Fatal("closed while the session was still alive")
	default:
	}

	gone.Store(true) // tmux session ended; an older guest keeps the stream open
	waitClosed(t, ch)
	<-done
	if !sh.closed.Load() {
		t.Fatal("shell connection was not closed")
	}
}

func TestPipeShellClosesShellWhenClientLeaves(t *testing.T) {
	ch, sh := newFakeChannel(), newFakeShell()
	done := make(chan struct{})
	go func() { pipeShell(ch, sh, nil, 0); close(done) }()

	_ = ch.Close() // the client disconnects
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("pipeShell did not return after the client left")
	}
	if !sh.closed.Load() {
		t.Fatal("shell connection was not closed")
	}
}
