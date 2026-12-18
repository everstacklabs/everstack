package firecracker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/firecracker/shellframe"
	"github.com/everstacklabs/everstack/internal/sandbox/logbuffer"
)

// firecrackerShellConn is a thin adapter that exposes the
// gateway-facing io.ReadWriteCloser contract on top of a vsock conn
// running the shellframe binary protocol.
//
// Why this is just a pipe now: the previous implementation parsed
// xterm bytes on the host (splitting on \r, handling backspace, etc.)
// and synthesized one-shot exec calls per command. That broke pasting,
// killed TUIs, made `cd` a hack, and dropped all PTY semantics. The
// real shell now runs in a guest-side PTY and we just shovel bytes.
//
// The adapter handles three things only:
//
//   - Read: surfaces TypeStdout frame payloads to whoever's reading
//     the gateway side (xterm via the fcagent grpc stream).
//   - Write: wraps incoming xterm bytes in TypeStdin frames.
//   - Resize: encodes window size into a TypeResize control frame.
//
// All shell semantics — line editing, history, signals, TUIs — live
// in the guest, exactly like ssh.
type firecrackerShellConn struct {
	ctx       context.Context
	cancel    context.CancelFunc
	backend   *FirecrackerBackend
	sandboxID string

	conn net.Conn

	// readPipe surfaces stdout-frame payloads to the consumer. We
	// write to readPipeW from the reader goroutine and the gateway
	// reads from readPipeR. An io.Pipe gives us back-pressure for
	// free: if the gateway is slow, the reader goroutine blocks
	// instead of buffering unbounded.
	readPipeR *io.PipeReader
	readPipeW *io.PipeWriter

	// writeMu serializes writes to conn. Stdin frames (gateway →
	// guest) and resize frames (control) both write; without the mutex
	// their frames could interleave on the wire and produce garbage.
	writeMu sync.Mutex

	closeOnce sync.Once

	// typed is set on the first stdin write; it ends the attach redraw for
	// the Logs tab's screen model (see shellLines.EndAttach).
	typed atomic.Bool

	// altScreen, on a reattach, delivers whether a program already owns the
	// screen (probeAltScreen). Nil when there is nothing to ask.
	altScreen <-chan altScreenResult
}

// shellAttachWindow bounds how long a new shell connection treats output as
// tmux's redraw of the screen it attached to, if the user doesn't type first.
const shellAttachWindow = time.Second

// shellAltProbeWait bounds how long a reattach holds the attach redraw open
// for the guest's answer to whether a program owns the screen.
const shellAltProbeWait = 2 * time.Second

func newFirecrackerShellConn(
	parent context.Context,
	backend *FirecrackerBackend,
	sandboxID string,
	conn net.Conn,
	altScreen <-chan altScreenResult,
) *firecrackerShellConn {
	ctx, cancel := context.WithCancel(parent)
	r, w := io.Pipe()
	c := &firecrackerShellConn{
		ctx:       ctx,
		cancel:    cancel,
		backend:   backend,
		sandboxID: sandboxID,
		conn:      conn,
		readPipeR: r,
		readPipeW: w,
		altScreen: altScreen,
	}

	// Note the shell session in the per-sandbox log buffer so the Logs
	// tab shows *something* the moment a user opens the shell — without
	// this, a manual sandbox with no Exec activity reads as "no logs
	// yet" forever.
	backend.getOrCreateLogs(sandboxID).Append(logbuffer.Entry{
		Timestamp: time.Now(),
		Stream:    "system",
		Line:      "shell session opened",
	})

	go c.readLoop()
	go func() {
		<-ctx.Done()
		_ = c.Close()
	}()
	return c
}

// Read returns bytes from the guest PTY (xterm display path).
func (c *firecrackerShellConn) Read(p []byte) (int, error) {
	return c.readPipeR.Read(p)
}

// Write sends bytes to the guest PTY's master (xterm keystrokes path).
func (c *firecrackerShellConn) Write(p []byte) (int, error) {
	if c.ctx.Err() != nil {
		return 0, io.EOF
	}
	c.typed.Store(true)
	if err := c.writeFrame(shellframe.TypeStdin, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Resize forwards a window-size change to the guest. Errors are
// non-fatal — a missed resize is a redraw issue, not a session-killer.
func (c *firecrackerShellConn) Resize(rows, cols uint16) error {
	if c.ctx.Err() != nil {
		return io.EOF
	}
	return c.writeFrame(shellframe.TypeResize, shellframe.EncodeResize(rows, cols))
}

// Close tears down both directions. Idempotent — the gateway may
// call this on its own cancel path, and the read loop may call it on
// guest EOF; we want exactly one cleanup.
func (c *firecrackerShellConn) Close() error {
	c.closeOnce.Do(func() {
		c.cancel()
		_ = c.conn.Close()
		_ = c.readPipeW.Close()
		_ = c.readPipeR.Close()
	})
	return nil
}

func (c *firecrackerShellConn) writeFrame(t shellframe.Type, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.ctx.Err() != nil {
		return io.EOF
	}
	return shellframe.WriteFrame(c.conn, t, payload)
}

// readLoop pumps guest → gateway. Each TypeStdout frame's payload is
// written verbatim to readPipe; each TypeExit frame's payload is
// logged and the session is closed.
func (c *firecrackerShellConn) readLoop() {
	defer c.Close()
	logs := c.backend.getOrCreateLogs(c.sandboxID)
	screen := newAttachingShellLines()
	attachStarted := time.Now()
	altScreen := c.altScreen
	// teeShell runs guest bytes through the screen model and logs the lines
	// it completes (flush=true: everything still unlogged). The bytes are
	// untrusted; the model is written not to panic on any input, and if it
	// ever does, shell logging stops for this session rather than the panic
	// taking down the process that serves every sandbox on this host.
	teeShell := func(p []byte, flush bool) {
		if screen == nil {
			return
		}
		defer func() {
			if r := recover(); r != nil {
				screen = nil
				logger.WithFields("sandbox_id", c.sandboxID, "panic", fmt.Sprint(r)).
					Error("firecracker_shell: log line assembly panicked; shell logging off for this session")
			}
		}()
		// On a reattach the guest is asked whether a program already owns
		// the screen; the attach redraw stays open until it answers (or
		// shellAltProbeWait passes), so a program's frames are never logged
		// before the model knows.
		if altScreen != nil {
			select {
			case r := <-altScreen:
				altScreen = nil
				if r.alt {
					screen.StartInApp(r.main)
				}
			default:
				if time.Since(attachStarted) > shellAltProbeWait {
					altScreen = nil
				}
			}
		}
		// The attach redraw is over once the user types, or after a second
		// (tmux sends it as one burst); output before then is not logged.
		if screen.Attaching() && altScreen == nil && (c.typed.Load() || time.Since(attachStarted) > shellAttachWindow) {
			screen.EndAttach()
		}
		var lines []string
		if flush {
			lines = screen.Flush()
		} else {
			lines = screen.Write(p)
		}
		now := time.Now()
		for _, l := range lines {
			logs.Append(logbuffer.Entry{Timestamp: now, Stream: "shell", Line: l})
		}
	}
	// Whatever is still on screen and unlogged when the session goes away
	// (a command typed without Enter, output without a trailing newline)
	// is logged on the way out.
	defer teeShell(nil, true)
	for {
		f, err := shellframe.ReadFrame(c.conn)
		if err != nil {
			if !errors.Is(err, io.EOF) && c.ctx.Err() == nil {
				c.backend.getOrCreateLogs(c.sandboxID).Append(logbuffer.Entry{
					Timestamp: time.Now(),
					Stream:    "system",
					Line:      fmt.Sprintf("shell read: %v", err),
				})
			}
			return
		}
		switch f.Type {
		case shellframe.TypeStdout:
			if _, err := c.readPipeW.Write(f.Payload); err != nil {
				return
			}
			// Tee the shell into the per-sandbox log buffer as the finished
			// lines a person sees on screen, not raw PTY frames. See
			// shellLines for why frames are the wrong unit.
			teeShell(f.Payload, false)
		case shellframe.TypeScrollback:
			// Write scrollback bytes directly to the pipe as-is. These are
			// pre-existing terminal history from tmux capture-pane, sent
			// once by the guest right after the ack on a reattach. The
			// gateway forwards them verbatim to xterm.js, which re-renders
			// the last N lines so the user sees continuity across a reconnect.
			// We do NOT tee into the log buffer — these bytes are replayed
			// history, not new activity.
			if len(f.Payload) > 0 {
				if _, err := c.readPipeW.Write(f.Payload); err != nil {
					return
				}
			}
		case shellframe.TypeExit:
			code, _ := shellframe.DecodeExit(f.Payload)
			teeShell(nil, true)
			c.backend.getOrCreateLogs(c.sandboxID).Append(logbuffer.Entry{
				Timestamp: time.Now(),
				Stream:    "system",
				Line:      fmt.Sprintf("shell session ended (exit %d)", code),
			})
			return
		default:
			// Unknown frame type from the guest. A future-version guest
			// might add new types; drop unknown frames silently so we
			// don't break the session.
		}
	}
}
