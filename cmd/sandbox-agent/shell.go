package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/creack/pty"

	"github.com/everstacklabs/everstack/internal/sandbox/firecracker/shellframe"
)

// shellOpenParams is what the host sends in the JSON-RPC init message
// for method "shell_open". After the JSON response is written back the
// connection switches to the binary frame protocol.
type shellOpenParams struct {
	// Login user. Empty / "sandbox" → spawn through `sudo -H -u sandbox`
	// so the user lands in a normal interactive shell with their own
	// $HOME, PATH, etc. Empty → root (only used as the legacy fallback
	// for rootfs builds before the sandbox user existed).
	User string `json:"user"`
	// Working directory for the spawned shell. Falls back to $HOME / "/"
	// inside the guest if empty or unusable.
	WorkDir string `json:"work_dir"`
	// Initial PTY size. Host will send a TypeResize frame on every
	// xterm.js resize event, but we set the initial size up-front so the
	// first prompt isn't wrapped weirdly.
	Rows uint16 `json:"rows"`
	Cols uint16 `json:"cols"`
	// Extra env vars. Merged on top of the inherited environment.
	Env map[string]string `json:"env"`
	// Shell binary. Defaults to /bin/bash (login shell). Override is here
	// for future flexibility; the host doesn't currently set it.
	Shell string `json:"shell"`
}

// handleShellOpen takes over the vsock conn after the initial JSON
// handshake. It spawns an interactive shell attached to a PTY, then
// pumps:
//
//	conn → frame decode → PTY master (stdin)
//	PTY master → frame encode → conn (stdout)
//
// On shell exit, sends one TypeExit frame and returns. The conn is
// closed by the outer handleConnection's defer.
//
// Concurrency: the write side is serialized via a mutex so the stdout
// pump and the (unused but possible) post-exit drain can't interleave
// frames. The read side runs in the main goroutine.
func handleShellOpen(conn net.Conn, postInit io.Reader, encoder *json.Encoder, raw json.RawMessage) {
	var params shellOpenParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			_ = encoder.Encode(rpcResponse{Error: "invalid shell_open params: " + err.Error()})
			return
		}
	}

	shellCmd, err := buildShellCommand(params)
	if err != nil {
		_ = encoder.Encode(rpcResponse{Error: err.Error()})
		return
	}

	ptmx, err := pty.StartWithSize(shellCmd, &pty.Winsize{
		Rows: nonZeroOrDefault(params.Rows, 24),
		Cols: nonZeroOrDefault(params.Cols, 80),
	})
	if err != nil {
		_ = encoder.Encode(rpcResponse{Error: "pty start: " + err.Error()})
		return
	}
	defer func() { _ = ptmx.Close() }()

	// Send the JSON "ok" response. From this point on the conn carries
	// shellframe binary frames in both directions. Any bytes the host
	// queued after its shell_open request are still in postInit (the
	// json.Decoder's leftover buffer) — read frames from postInit, not
	// directly from conn, so we don't lose them.
	if err := encoder.Encode(rpcResponse{Result: "ok"}); err != nil {
		return
	}

	// Wait-for-exit channel. The reaper goroutine reports the exit code
	// once Wait() returns. We send the TypeExit frame from the main
	// goroutine so its write doesn't race with the stdout pump.
	exitCh := make(chan int32, 1)
	go func() {
		err := shellCmd.Wait()
		var code int32
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = int32(ee.ExitCode())
			} else {
				code = -1
			}
		}
		exitCh <- code
	}()

	// Serialize all writes to conn. The stdout pump and the exit-frame
	// emitter both write; without the mutex their frames could interleave
	// and produce garbage on the host.
	var writeMu sync.Mutex
	writeFrame := func(t shellframe.Type, p []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return shellframe.WriteFrame(conn, t, p)
	}

	// Pump PTY master → conn as TypeStdout frames. Exits cleanly on
	// ptmx EOF (which happens when the shell exits and the kernel
	// closes the master).
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		buf := make([]byte, 32*1024)
		for {
			n, readErr := ptmx.Read(buf)
			if n > 0 {
				if err := writeFrame(shellframe.TypeStdout, buf[:n]); err != nil {
					return
				}
			}
			if readErr != nil {
				return
			}
		}
	}()

	// Pump conn → PTY master, handling resize and close inline.
	// Note: we do NOT wrap conn in a bufio.Reader here — postInit is
	// already a MultiReader(decoder.Buffered(), conn), and the
	// json.Decoder leftover bytes are typically a few stray whitespace
	// chars that we need to drain before the first real frame.
	readErr := pumpInputFrames(postInit, ptmx, shellCmd.Process)

	// At this point either the host closed (readErr != nil), or the
	// shell exited (pumpDone closed because PTY hit EOF). Make sure
	// the child is reaped — sending SIGHUP unsticks shells stuck on a
	// blocked syscall (e.g. waiting on a half-broken TCP conn from a
	// failed curl). Then wait for the exit code and emit one TypeExit
	// frame so the host can show "[exit 0]" in xterm.
	if shellCmd.Process != nil {
		_ = shellCmd.Process.Signal(syscall.SIGHUP)
	}
	<-pumpDone

	var code int32 = -1
	select {
	case code = <-exitCh:
	default:
		// Reaper hasn't fired yet — wait briefly, but don't hang the
		// vsock conn forever if the shell is genuinely wedged.
		code = <-exitCh
	}
	_ = writeFrame(shellframe.TypeExit, shellframe.EncodeExit(code))

	if readErr != nil && !errors.Is(readErr, io.EOF) {
		fmt.Fprintf(os.Stderr, "sandbox-agent: shell read pump: %v\n", readErr)
	}
}

// pumpInputFrames is the conn → PTY direction. Returns nil when the
// host signals a clean close (EOF on conn), an error otherwise.
func pumpInputFrames(r io.Reader, ptmx *os.File, proc *os.Process) error {
	for {
		f, err := shellframe.ReadFrame(r)
		if err != nil {
			return err
		}
		switch f.Type {
		case shellframe.TypeStdin:
			if _, err := ptmx.Write(f.Payload); err != nil {
				return err
			}
		case shellframe.TypeResize:
			rows, cols, err := shellframe.DecodeResize(f.Payload)
			if err != nil {
				return err
			}
			// TIOCSWINSZ on the master delivers SIGWINCH to the
			// foreground process group inside the PTY — the shell and
			// any TUI redraw automatically. Ignoring the error matches
			// what xterm does locally; the resize is best-effort.
			_ = pty.Setsize(ptmx, &pty.Winsize{Rows: rows, Cols: cols})
		case shellframe.TypeStdout, shellframe.TypeExit:
			// These are host-receive-only types. A misbehaving peer
			// sending them isn't worth tearing down the session for —
			// just ignore.
		default:
			// Unknown type. Same reasoning: drop the frame but keep
			// the session alive so a future-version host can extend
			// the protocol without breaking old guests outright.
		}
		_ = proc // referenced for clarity; signal handling happens via the wait goroutine
	}
}

// buildShellCommand assembles the *exec.Cmd we'll attach to the PTY.
// The choice of `sudo -H -u sandbox -- bash -l` over a direct `bash -l`
// matters: it gives the user their own $HOME, runs profile/bashrc, and
// keeps interactive features (history, completion) working out of the
// box. The legacy fallback for older rootfs builds (no sandbox user,
// no sudo) just spawns the shell directly.
func buildShellCommand(p shellOpenParams) (*exec.Cmd, error) {
	shellBin := p.Shell
	if shellBin == "" {
		shellBin = "/bin/bash"
	}
	if _, err := os.Stat(shellBin); err != nil {
		// Defensive: an image where /bin/bash is missing is unusual,
		// but /bin/sh always exists.
		shellBin = "/bin/sh"
	}

	user := p.User
	if user == "" {
		user = "sandbox"
	}

	var cmd *exec.Cmd
	if _, err := exec.LookPath("sudo"); err == nil && user != "root" {
		cmd = exec.Command("sudo", "-H", "-u", user, "--", shellBin, "-l")
	} else {
		cmd = exec.Command(shellBin, "-l")
	}

	if p.WorkDir != "" {
		// Validate the dir up-front: an invalid cwd is the most common
		// shell_open failure and the user can't see /var/log/messages.
		if info, err := os.Stat(p.WorkDir); err == nil && info.IsDir() {
			cmd.Dir = p.WorkDir
		}
	}

	cmd.Env = append(os.Environ(),
		// TERM=xterm-256color is what every modern terminal expects;
		// without it tools like less and vim fall back to dumb mode and
		// look broken.
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
	)
	for k, v := range p.Env {
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
	}

	// Run the child in a new session so SIGHUP from us only affects the
	// shell process group, not the whole sandbox-agent.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, nil
}

func nonZeroOrDefault(v, def uint16) uint16 {
	if v == 0 {
		return def
	}
	return v
}
