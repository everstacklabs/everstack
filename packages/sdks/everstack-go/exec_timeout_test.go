package everstack

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestExecRequestTimeoutCoversTheCommand(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want time.Duration
	}{
		{1200, 21 * time.Minute},          // a 20 minute command, plus a minute
		{int64(1200), 21 * time.Minute},   // any integer type a caller may put in the map
		{float64(1200), 21 * time.Minute}, // what a decoded JSON body holds
		{7200, 61 * time.Minute},          // the gateway runs a command for an hour at most
		{nil, 2 * time.Minute},            // unset: the gateway's 60 s default
		{0, 2 * time.Minute},
	} {
		if got := execRequestTimeout(tc.in); got != tc.want {
			t.Errorf("execRequestTimeout(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// A synchronous exec answers only when the command ends, so it must outlast a
// client timeout shorter than the command; other calls keep the client timeout,
// and a caller's own deadline still wins.
func TestSyncExecOutlastsTheClientTimeout(t *testing.T) {
	srv := newMockServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, `{"exit_code":0}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient("key", WithBaseURL(srv.URL), WithHTTPClient(srv.client), WithTimeout(50*time.Millisecond))
	exec := func(ctx context.Context, body map[string]any) error {
		_, err := c.Agents.Sandboxes.Process.ExecuteSessionCommand(ctx, "sbx_1", "ps_1", body)
		return err
	}

	if err := exec(context.Background(), map[string]any{"command": "sleep 1", "timeout_seconds": 1}); err != nil {
		t.Fatalf("sync exec: %v", err)
	}
	if err := exec(context.Background(), map[string]any{"command": "sleep 1", "run_async": true}); err == nil {
		t.Fatal("async exec should keep the 50ms client timeout")
	}
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := exec(short, map[string]any{"command": "sleep 1"}); err == nil {
		t.Fatal("a caller's deadline should still end a sync exec")
	}
}
