package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// ANSI color helpers for the connection banner.
const (
	ansiReset = "\033[0m"
	ansiBold  = "\033[1m"
	ansiDim   = "\033[2m"
	ansiCyan  = "\033[36m"
	ansiGreen = "\033[32m"
)

// sandboxInfo holds metadata displayed in the connection banner.
type sandboxInfo struct {
	Name      string
	ID        string
	Image     string
	Status    string
	SessionID string
}

// wsShellMessage mirrors the server-side shellMessage envelope.
type wsShellMessage struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
	Cols uint16 `json:"cols,omitempty"`
}

// wsShellEvent mirrors the server-side shellServerEvent envelope —
// control frames the server sends as MessageText (data frames stay
// binary). The CLI uses these to learn the persistent shell session
// ID so it can pass it back as ?shell_session=… on reconnect.
type wsShellEvent struct {
	Type       string `json:"type"`
	SessionID  string `json:"session_id,omitempty"`
	Reattached bool   `json:"reattached,omitempty"`
	Message    string `json:"message,omitempty"`
}

// printConnectionBanner prints a branded header before dropping into the shell.
func printConnectionBanner(w io.Writer, info sandboxInfo) {
	fmt.Fprintf(w, "\n")
	fmt.Fprintf(w, "  %s%s◆ Everstack Sandbox%s\n", ansiBold, ansiCyan, ansiReset)
	fmt.Fprintf(w, "  %s│%s %sname:%s  %s\n", ansiDim, ansiReset, ansiDim, ansiReset, info.Name)
	if info.ID != "" {
		fmt.Fprintf(w, "  %s│%s %sid:%s    %s\n", ansiDim, ansiReset, ansiDim, ansiReset, info.ID)
	}
	if info.Image != "" {
		fmt.Fprintf(w, "  %s│%s %simage:%s %s\n", ansiDim, ansiReset, ansiDim, ansiReset, info.Image)
	}
	fmt.Fprintf(w, "  %s╰%s %sstatus:%s %s%s%s\n", ansiDim, ansiReset, ansiDim, ansiReset, ansiGreen, info.Status, ansiReset)
	fmt.Fprintf(w, "\n")
}

var (
	errShellDetached = errors.New("shell detached")
	errSandboxGone   = errors.New("sandbox is no longer running")
	errShellRejected = errors.New("SSH authentication rejected. Check evs sandbox ssh-keys list or specify --identity-file")
	errRecovering    = errors.New("sandbox is recovering")
)

// A single terminal reader survives reconnects. Only forward input once the
// remote shell has announced its session or produced output.
type shellTerminal struct {
	fd     int
	stdout io.Writer
	conn   atomic.Pointer[websocket.Conn]
}

func (t *shellTerminal) readInput(ctx context.Context, cancel context.CancelCauseFunc) {
	fds := []unix.PollFd{{Fd: int32(t.fd), Events: unix.POLLIN}}
	buf := make([]byte, 4096)
	for ctx.Err() == nil {
		// A blocking stdin.Read would leave the previous session consuming
		// keystrokes after a reconnect or after returning to the local shell.
		n, err := unix.Poll(fds, 75)
		if err == unix.EINTR || n == 0 && err == nil {
			continue
		}
		if err != nil {
			cancel(err)
			return
		}
		n, err = unix.Read(t.fd, buf)
		if err == unix.EINTR || err == unix.EAGAIN {
			continue
		}
		if err != nil {
			cancel(err)
			return
		}
		conn := t.conn.Load()
		if n == 0 || bytes.IndexByte(buf[:n], 0x1d) >= 0 { // Ctrl+]
			cancel(errShellDetached)
			return
		}
		if conn == nil {
			if bytes.IndexByte(buf[:n], 0x03) >= 0 { // Ctrl+C while disconnected
				cancel(context.Canceled)
				return
			}
			continue
		}
		payload, _ := json.Marshal(wsShellMessage{Type: "input", Data: string(buf[:n])})
		// A failed write also wakes Read, which owns reconnect decisions.
		_ = conn.Write(ctx, websocket.MessageText, payload)
	}
}

func runWebSocketShell(cmd *cobra.Command, apiBaseURL, sandboxIDOrName, sessionID string, auth *shellAuthParams, identityFile string) error {
	stdin, ok := cmd.InOrStdin().(*os.File)
	if !ok || !term.IsTerminal(int(stdin.Fd())) {
		return fmt.Errorf("WebSocket shell requires an interactive terminal")
	}
	timeout := requestTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	terminal := &shellTerminal{fd: int(stdin.Fd()), stdout: cmd.OutOrStdout()}
	fmt.Fprintln(cmd.ErrOrStderr(), "Ctrl+] disconnects. Ctrl+C cancels while connecting.")
	signals, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	oldState, err := term.MakeRaw(terminal.fd)
	if err != nil {
		return fmt.Errorf("failed to set terminal raw mode: %w", err)
	}
	defer term.Restore(terminal.fd, oldState)
	ctx, cancel := context.WithCancelCause(signals)
	done := make(chan struct{})
	go func() {
		defer close(done)
		terminal.readInput(ctx, cancel)
	}()
	defer func() { cancel(nil); <-done }()

	// Bound the whole outage, including backoff and silent handshakes.
	// Healthy, idle shells have no connection deadline.
	deadline := time.Now().Add(timeout)
	delay := time.Second
	var persistentID string
	for {
		start := time.Now()
		attempt, finish := context.WithDeadline(ctx, deadline)
		id, err := terminal.session(ctx, attempt, apiBaseURL, sandboxIDOrName, sessionID, auth, persistentID)
		finish()
		if id != "" {
			persistentID = id
		}
		if ctx.Err() != nil {
			switch context.Cause(ctx) {
			case errShellDetached:
				fmt.Fprint(cmd.ErrOrStderr(), "\r\nDisconnected.\r\n")
				return nil
			case context.Canceled:
				fmt.Fprint(cmd.ErrOrStderr(), "\r\nConnection cancelled.\r\n")
				return &cmdutil.ExitCodeError{Code: 130}
			default:
				return context.Cause(ctx)
			}
		}
		if err == nil || errors.Is(err, errShellRejected) || errors.Is(err, errSandboxGone) {
			return err
		}
		if time.Since(start) >= timeout && id != "" {
			deadline = time.Now().Add(timeout)
			delay = time.Second
		}
		if time.Until(deadline) <= 0 || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("sandbox shell connection timed out after %s", timeout)
		}
		if persistentID == "" && !errors.Is(err, errRecovering) {
			return err
		}
		pause := min(delay, time.Until(deadline))
		fmt.Fprintf(cmd.ErrOrStderr(), "\r\nShell disconnected. Retrying in %s. Press Ctrl+C to cancel.\r\n", pause.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			if errors.Is(context.Cause(ctx), errShellDetached) {
				return nil
			}
			return &cmdutil.ExitCodeError{Code: 130}
		case <-time.After(pause):
		}
		if time.Until(deadline) <= 0 {
			return fmt.Errorf("sandbox shell connection timed out after %s", timeout)
		}
		// An attached session can outlive the signature validity window.
		auth, err = signShellAuth(sandboxIDOrName, identityFile)
		if err != nil {
			return fmt.Errorf("sign shell reconnect: %w", err)
		}
		delay = min(2*delay, 8*time.Second)
	}
}

func (t *shellTerminal) session(ctx, attempt context.Context, baseURL, id, sessionID string, auth *shellAuthParams, persistentID string) (string, error) {
	wsURL := httpToWS(baseURL) + "/v1/sandbox/instances/" + url.PathEscape(id) + "/shell"
	if sessionID != "" {
		wsURL = httpToWS(baseURL) + "/v1/sandbox/" + url.PathEscape(sessionID) + "/shell"
	}
	params := url.Values{"ts": {auth.Timestamp}, "sig": {auth.Signature}, "fp": {auth.Fingerprint}, "alg": {auth.Algorithm}}
	if persistentID != "" {
		params.Set("shell_session", persistentID)
	}
	conn, resp, err := websocket.Dial(attempt, wsURL+"?"+params.Encode(), nil)
	if err != nil {
		// The URL carries the signature. Keep it out of diagnostics.
		if attempt.Err() != nil {
			return "", attempt.Err()
		}
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized, http.StatusForbidden:
				return "", errShellRejected
			case http.StatusGone, http.StatusNotFound:
				return "", errSandboxGone
			}
			return "", fmt.Errorf("shell connection failed (HTTP %d)", resp.StatusCode)
		}
		return "", errors.New("could not connect to the sandbox shell")
	}
	defer conn.CloseNow()
	defer t.conn.Store(nil)
	resize := func(ctx context.Context) {
		if cols, rows, err := term.GetSize(t.fd); err == nil && rows > 0 && cols > 0 {
			sendResize(ctx, conn, uint16(rows), uint16(cols))
		}
	}
	resize(attempt)
	changes := make(chan os.Signal, 1)
	signal.Notify(changes, syscall.SIGWINCH)
	defer signal.Stop(changes)
	sessionCtx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-changes:
				resize(sessionCtx)
			}
		}
	}()

	readCtx := attempt
	var assigned string
	for {
		kind, data, err := conn.Read(readCtx)
		if err != nil {
			var closeErr websocket.CloseError
			if errors.As(err, &closeErr) {
				switch closeErr.Reason {
				case "sandbox_gone":
					return assigned, errSandboxGone
				case "sandbox_recovering":
					return assigned, errRecovering
				case "session_gone", "shell session is gone":
					return assigned, nil
				}
				if closeErr.Code == websocket.StatusNormalClosure {
					return assigned, nil
				}
			}
			if errors.Is(err, io.EOF) {
				return assigned, nil
			}
			return assigned, err
		}
		if kind == websocket.MessageText {
			var event wsShellEvent
			if json.Unmarshal(data, &event) == nil && event.Type != "" {
				switch event.Type {
				case "session_gone":
					return assigned, nil
				case "sandbox_gone":
					return assigned, errSandboxGone
				case "sandbox_recovering":
					return assigned, errRecovering
				case "session":
					assigned = event.SessionID
					readCtx = ctx
					t.conn.Store(conn)
				}
				continue
			}
		}
		readCtx = ctx
		t.conn.Store(conn)
		if _, err := t.stdout.Write(data); err != nil {
			return "", err
		}
	}
}

func sendResize(ctx context.Context, conn *websocket.Conn, rows, cols uint16) {
	msg := wsShellMessage{
		Type: "resize",
		Rows: rows,
		Cols: cols,
	}
	data, _ := json.Marshal(msg)
	conn.Write(ctx, websocket.MessageText, data)
}

// httpToWS converts an HTTP(S) URL to a WS(S) URL.
func httpToWS(u string) string {
	u = strings.TrimRight(u, "/")
	if strings.HasPrefix(u, "https://") {
		return "wss://" + strings.TrimPrefix(u, "https://")
	}
	if strings.HasPrefix(u, "http://") {
		return "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u
}
