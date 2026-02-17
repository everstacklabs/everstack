package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/coder/websocket"
	"golang.org/x/term"
)

// ANSI color helpers for the connection banner.
const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiCyan   = "\033[36m"
	ansiGreen  = "\033[32m"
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

// runWebSocketShell connects to the sandbox shell WebSocket endpoint and
// bridges it to the local terminal in raw mode.
//
// Connection strategy:
//  1. If info contains a SessionID, use the existing session-based route
//     (/v1/sandbox/{session_id}/shell) which works on all server versions.
//  2. Otherwise, try the instance-based route
//     (/v1/sandbox/instances/{sandbox_id}/shell) which requires the new server code.
//
// If auth is non-nil, the signed SSH key parameters are appended as query
// parameters for server-side authentication.
func runWebSocketShell(ctx context.Context, apiBaseURL, sandboxIDOrName string, info *sandboxInfo, auth *shellAuthParams) error {
	// Print connection banner before entering raw mode
	if info != nil {
		printConnectionBanner(os.Stderr, *info)
	}

	// Determine WebSocket URL based on available info
	wsBase := httpToWS(apiBaseURL)
	var wsURL string
	if info != nil && info.SessionID != "" {
		// Use session-based route (works on all server versions)
		wsURL = wsBase + "/v1/sandbox/" + info.SessionID + "/shell"
	} else {
		// Fall back to instance-based route (requires new server code)
		wsURL = wsBase + "/v1/sandbox/instances/" + sandboxIDOrName + "/shell"
	}

	// Append auth query parameters if provided
	if auth != nil {
		params := url.Values{}
		params.Set("ts", auth.Timestamp)
		params.Set("sig", auth.Signature)
		params.Set("fp", auth.Fingerprint)
		params.Set("alg", auth.Algorithm)
		wsURL += "?" + params.Encode()
	}

	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{},
	})
	if err != nil {
		return fmt.Errorf("websocket connect: %w", err)
	}
	defer conn.CloseNow()

	// Put terminal into raw mode
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("stdin is not a terminal; WebSocket shell requires an interactive terminal")
	}
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return fmt.Errorf("failed to set terminal raw mode: %w", err)
	}
	defer term.Restore(fd, oldState)

	// Send initial terminal size
	if cols, rows, err := term.GetSize(fd); err == nil && rows > 0 && cols > 0 {
		sendResize(ctx, conn, uint16(rows), uint16(cols))
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Handle SIGWINCH for terminal resize
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGWINCH)
	defer signal.Stop(sigCh)

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-sigCh:
				if cols, rows, err := term.GetSize(fd); err == nil && rows > 0 && cols > 0 {
					sendResize(ctx, conn, uint16(rows), uint16(cols))
				}
			}
		}
	}()

	// Read from WebSocket → write to stdout
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			os.Stdout.Write(data)
		}
	}()

	// Read from stdin → send to WebSocket
	go func() {
		buf := make([]byte, 1024)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				msg := wsShellMessage{
					Type: "input",
					Data: string(buf[:n]),
				}
				data, _ := json.Marshal(msg)
				if wErr := conn.Write(ctx, websocket.MessageText, data); wErr != nil {
					cancel()
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					cancel()
				}
				return
			}
		}
	}()

	// Wait for shell to exit or context cancellation
	select {
	case <-done:
	case <-ctx.Done():
	}

	conn.Close(websocket.StatusNormalClosure, "")
	return nil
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
