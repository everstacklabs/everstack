package sandbox

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func TestWebSocketShellDisconnect(t *testing.T) {
	for _, mode := range []string{"silent", "gone close", "gone event", "detach", "cancel backoff", "recovering timeout"} {
		t.Run(mode, func(t *testing.T) {
			master, slave, err := pty.Open()
			if err != nil {
				t.Skip(err)
			}
			defer master.Close()
			defer slave.Close()
			before, err := term.GetState(int(slave.Fd()))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer c.CloseNow()
				if mode != "silent" {
					if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"session","session_id":"pty-1"}`)); err != nil {
						t.Error(err)
						return
					}
				}
				switch mode {
				case "gone close":
					c.Close(websocket.StatusGoingAway, "sandbox_gone")
					return
				case "gone event":
					c.Write(ctx, websocket.MessageText, []byte(`{"type":"sandbox_gone"}`))
				case "cancel backoff", "recovering timeout":
					c.Close(websocket.StatusGoingAway, "sandbox_recovering")
					return
				case "detach":
					c.Write(ctx, websocket.MessageBinary, []byte("ready\n"))
				}
				for {
					if _, _, err := c.Read(ctx); err != nil {
						return
					}
				}
			}))
			defer srv.Close()
			cmd := &cobra.Command{}
			cmd.SetContext(ctx)
			cmd.SetIn(slave)
			cmd.SetOut(slave)
			cmd.SetErr(slave)
			prev := requestTimeout
			defer func() { requestTimeout = prev }()
			requestTimeout = 2 * time.Second
			if mode == "silent" || mode == "recovering timeout" {
				requestTimeout = 250 * time.Millisecond
			}
			if mode == "detach" || mode == "cancel backoff" {
				go func() {
					reader := bufio.NewReader(master)
					for {
						line, err := reader.ReadString('\n')
						if err != nil {
							return
						}
						if strings.Contains(line, "ready") {
							master.Write([]byte{0x1d})
							return
						}
						if strings.Contains(line, "Retrying") {
							master.Write([]byte{3})
							return
						}
					}
				}()
			}
			err = runWebSocketShell(cmd, srv.URL, "sbx_123", "", &shellAuthParams{}, "")
			if calls.Load() != 1 || ctx.Err() != nil {
				t.Fatalf("expected one bounded attempt, got %d, error %v", calls.Load(), err)
			}
			switch mode {
			case "silent", "recovering timeout":
				if err == nil || !strings.Contains(err.Error(), "timed out") {
					t.Fatalf("expected timeout, got %v", err)
				}
			case "gone close", "gone event":
				if !errors.Is(err, errSandboxGone) {
					t.Fatalf("expected terminal failure, got %v", err)
				}
			case "cancel backoff":
				var exit *cmdutil.ExitCodeError
				if !errors.As(err, &exit) || exit.Code != 130 {
					t.Fatalf("expected interrupt, got %v", err)
				}
			case "detach":
				if err != nil {
					t.Fatal(err)
				}
			}
			after, err := term.GetState(int(slave.Fd()))
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("terminal not restored: %v", err)
			}
		})
	}
}
