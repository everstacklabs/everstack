package serve

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

// A request that outlives the shutdown budget (a long function call, a
// streaming completion) must be stopped, so it ends and is recorded before its
// environment is removed, and running out of budget is not a failed exit.
func TestShutdownStopsRequestsThatOutliveTheBudget(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(stopped)
		case <-time.After(30 * time.Second):
		}
	})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String())
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the handler")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := shutdownServer(ctx, server); err != nil {
		t.Fatalf("shutdownServer() = %v, want nil once lingering requests are stopped", err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the in-flight request was still running after shutdown")
	}
}
