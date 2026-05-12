package firecracker

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/logbuffer"
)

// firecrackerShellConn provides a line-oriented shell over vsock exec calls.
// It is not a full PTY, but supports common shell workflows from the UI/SSH.
type firecrackerShellConn struct {
	ctx       context.Context
	cancel    context.CancelFunc
	backend   *FirecrackerBackend
	sandboxID string

	pr *io.PipeReader
	pw *io.PipeWriter

	mu     sync.Mutex
	closed bool
	input  []byte
	cwd    string
	prevCR bool
}

func newFirecrackerShellConn(parent context.Context, backend *FirecrackerBackend, sandboxID string) *firecrackerShellConn {
	ctx, cancel := context.WithCancel(parent)
	pr, pw := io.Pipe()
	c := &firecrackerShellConn{
		ctx:       ctx,
		cancel:    cancel,
		backend:   backend,
		sandboxID: sandboxID,
		pr:        pr,
		pw:        pw,
		cwd:       "/trooper",
	}
	// Note the shell session in the per-sandbox log buffer so the Logs tab
	// shows *something* the moment a user opens the shell — without this,
	// a manual sandbox with no Exec activity reads as "no logs yet" forever.
	backend.getOrCreateLogs(sandboxID).Append(logbuffer.Entry{
		Timestamp: time.Now(),
		Stream:    "system",
		Line:      "shell session opened",
	})
	go func() {
		<-ctx.Done()
		_ = c.Close()
	}()
	return c
}

func (c *firecrackerShellConn) start(cmd []string) {
	c.writeOutput("Connected to Firecracker sandbox\r\n")
	if len(cmd) > 0 && !(len(cmd) == 1 && (cmd[0] == "/bin/sh" || cmd[0] == "sh")) {
		c.runCommand(strings.Join(cmd, " "))
		return
	}
	c.writePrompt()
}

func (c *firecrackerShellConn) Read(p []byte) (int, error) {
	return c.pr.Read(p)
}

func (c *firecrackerShellConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, io.EOF
	}

	var commands []string
	for _, b := range p {
		switch b {
		case '\r':
			cmd := strings.TrimSpace(string(c.input))
			c.input = c.input[:0]
			c.writeOutputLocked("\r\n")
			commands = append(commands, cmd)
			c.prevCR = true
		case '\n':
			if c.prevCR {
				c.prevCR = false
				continue
			}
			cmd := strings.TrimSpace(string(c.input))
			c.input = c.input[:0]
			c.writeOutputLocked("\r\n")
			commands = append(commands, cmd)
		case 0x03: // Ctrl-C
			c.input = c.input[:0]
			c.writeOutputLocked("^C\r\n")
			commands = append(commands, "")
			c.prevCR = false
		case 0x7f, '\b':
			if len(c.input) > 0 {
				c.input = c.input[:len(c.input)-1]
				c.writeOutputLocked("\b \b")
			}
			c.prevCR = false
		default:
			if b >= 0x20 || b == '\t' {
				c.input = append(c.input, b)
				c.writeOutputLocked(string([]byte{b}))
			}
			c.prevCR = false
		}
	}
	c.mu.Unlock()

	for _, cmd := range commands {
		if err := c.runCommand(cmd); err != nil {
			return len(p), err
		}
	}
	return len(p), nil
}

func (c *firecrackerShellConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()

	c.cancel()
	_ = c.pw.Close()
	return c.pr.Close()
}

func (c *firecrackerShellConn) runCommand(cmd string) error {
	if c.ctx.Err() != nil {
		return io.EOF
	}
	if cmd == "" {
		c.writePrompt()
		return nil
	}
	// Capture the user-typed command in the shared log buffer so the Logs
	// tab reflects interactive shell activity, not just agent Exec calls.
	// Exec also logs (verbosely, with the sudo wrapper) — this entry is
	// the clean operator-facing trace of what the human ran.
	c.backend.getOrCreateLogs(c.sandboxID).Append(logbuffer.Entry{
		Timestamp: time.Now(),
		Stream:    "shell",
		Line:      "$ " + cmd,
	})
	if cmd == "exit" || cmd == "logout" {
		c.writeOutput("logout\r\n")
		return c.Close()
	}

	if strings.HasPrefix(cmd, "cd ") || cmd == "cd" {
		return c.runCD(cmd)
	}

	result, err := c.execShellCommand(cmd, 10*time.Minute)
	if err != nil {
		c.writeOutput("error: " + err.Error() + "\r\n")
		c.writePrompt()
		return nil
	}

	if result.Stdout != "" {
		c.writeOutput(toCRLF(result.Stdout))
		if !strings.HasSuffix(result.Stdout, "\n") {
			c.writeOutput("\r\n")
		}
	}
	if result.Stderr != "" {
		c.writeOutput(toCRLF(result.Stderr))
		if !strings.HasSuffix(result.Stderr, "\n") {
			c.writeOutput("\r\n")
		}
	}
	if result.ExitCode != 0 && result.Stderr == "" {
		c.writeOutput(fmt.Sprintf("exit status %d\r\n", result.ExitCode))
	}

	c.writePrompt()
	return nil
}

func (c *firecrackerShellConn) runCD(cmd string) error {
	target := strings.TrimSpace(strings.TrimPrefix(cmd, "cd"))
	if target == "" || target == "~" {
		target = "/trooper"
	}
	if !filepath.IsAbs(target) {
		target = filepath.Clean(filepath.Join(c.getCWD(), target))
	}

	result, err := c.backend.Exec(c.ctx, c.sandboxID, sandbox.ExecRequest{
		Command: []string{"sudo", "-H", "-u", "sandbox", "--", "sh", "-lc", `cd "$1" && pwd`, "sh", target},
		WorkDir: c.getCWD(),
		Timeout: 15 * time.Second,
	})
	if err != nil || (result != nil && result.ExitCode == 127 && strings.Contains(result.Stderr, "sudo")) {
		result, err = c.backend.Exec(c.ctx, c.sandboxID, sandbox.ExecRequest{
			Command: []string{"sh", "-lc", `cd "$1" && pwd`, "sh", target},
			WorkDir: c.getCWD(),
			Timeout: 15 * time.Second,
		})
	}
	if err != nil {
		c.writeOutput("cd: " + err.Error() + "\r\n")
		c.writePrompt()
		return nil
	}
	if result.ExitCode != 0 {
		msg := strings.TrimSpace(result.Stderr)
		if msg == "" {
			msg = "failed to change directory"
		}
		c.writeOutput("cd: " + msg + "\r\n")
		c.writePrompt()
		return nil
	}

	newCWD := strings.TrimSpace(result.Stdout)
	if newCWD != "" {
		c.mu.Lock()
		c.cwd = newCWD
		c.mu.Unlock()
	}
	c.writePrompt()
	return nil
}

func (c *firecrackerShellConn) execShellCommand(cmd string, timeout time.Duration) (*sandbox.ExecResult, error) {
	result, err := c.backend.Exec(c.ctx, c.sandboxID, sandbox.ExecRequest{
		Command: []string{"sudo", "-H", "-u", "sandbox", "--", "sh", "-lc", cmd},
		WorkDir: c.getCWD(),
		Timeout: timeout,
	})
	if err == nil && !(result != nil && result.ExitCode == 127 && strings.Contains(result.Stderr, "sudo")) {
		return result, nil
	}

	// Compatibility for already-running VMs that were booted from an older
	// rootfs before the sandbox user/sudo layer existed.
	return c.backend.Exec(c.ctx, c.sandboxID, sandbox.ExecRequest{
		Command: []string{"sh", "-lc", cmd},
		WorkDir: c.getCWD(),
		Timeout: timeout,
	})
}

func (c *firecrackerShellConn) writePrompt() {
	c.writeOutput(fmt.Sprintf("◆ %s $ ", c.getCWD()))
}

func (c *firecrackerShellConn) getCWD() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cwd
}

func (c *firecrackerShellConn) writeOutput(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writeOutputLocked(s)
}

func (c *firecrackerShellConn) writeOutputLocked(s string) {
	if c.closed || s == "" {
		return
	}
	_, _ = c.pw.Write([]byte(s))
}

func toCRLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}
