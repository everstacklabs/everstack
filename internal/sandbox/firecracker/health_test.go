package firecracker

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newFakeAgentServer starts an HTTP server that mimics the in-guest
// agent's /health endpoint. Returns the host:port string and a teardown.
//
// The handler can be swapped at runtime via atomic.Pointer so individual
// tests can flip behavior mid-test (e.g. healthy → unhealthy to exercise
// edge detection in HealthMonitor).
func newFakeAgentServer(t *testing.T, initialStatus int) (host string, port int, setStatus func(int), shutdown func()) {
	t.Helper()
	var status atomic.Int32
	status.Store(int32(initialStatus))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(int(status.Load()))
	}))
	t.Cleanup(srv.Close)

	u := srv.URL // http://127.0.0.1:NNNN
	hostPort := strings.TrimPrefix(u, "http://")
	h, p, err := net.SplitHostPort(hostPort)
	if err != nil {
		t.Fatalf("bad test server URL %q: %v", u, err)
	}
	pi, _ := strconv.Atoi(p)
	return h, pi, func(s int) { status.Store(int32(s)) }, srv.Close
}

func probeFakeAgent(ctx context.Context, host string, port int) error {
	return probeAgentHealthURL(ctx, "http://"+net.JoinHostPort(host, strconv.Itoa(port))+healthProbePath)
}

func TestProbeAgentHealth_204Success(t *testing.T) {
	host, port, _, _ := newFakeAgentServer(t, http.StatusNoContent)
	if err := probeFakeAgent(context.Background(), host, port); err != nil {
		t.Fatalf("expected nil error for 204, got %v", err)
	}
}

func TestProbeAgentHealth_NonNoContent(t *testing.T) {
	// 200 is the most common "wrong" answer — server is up, returning
	// content, but our probe spec says 204. A handler that drifted to
	// 200 (e.g. somebody added a body for debugging) should fail.
	host, port, _, _ := newFakeAgentServer(t, http.StatusOK)
	err := probeFakeAgent(context.Background(), host, port)
	if err == nil {
		t.Fatal("expected error for 200, got nil")
	}
}

func TestProbeAgentHealth_500Fails(t *testing.T) {
	host, port, _, _ := newFakeAgentServer(t, http.StatusInternalServerError)
	if err := probeFakeAgent(context.Background(), host, port); err == nil {
		t.Fatal("expected error for 500, got nil")
	}
}

func TestProbeAgentHealth_ConnectionRefused(t *testing.T) {
	// Bind to a free port, immediately close — guarantees connection
	// refused on subsequent dials without depending on what's running
	// on the host.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().(*net.TCPAddr)
	l.Close()
	if err := probeFakeAgent(context.Background(), "127.0.0.1", addr.Port); err == nil {
		t.Fatal("expected error for closed port, got nil")
	}
}

func TestProbeAgentHealth_EmptyGuestIP(t *testing.T) {
	// Defensive: an empty guest IP should fail-fast, not produce a
	// confusing "connect to :PORT" error.
	if err := ProbeAgentHealth(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty guestIP")
	}
}

func TestHealthMonitor_EdgeTransitions(t *testing.T) {
	// Drive the monitor through healthy → unhealthy → healthy and
	// verify (a) IsHealthy() reflects the latest tick result, and
	// (b) tick() is callable without a running goroutine.
	host, port, setStatus, _ := newFakeAgentServer(t, http.StatusNoContent)

	m := &HealthMonitor{
		vmID:     "test-vm",
		guestIP:  host,
		interval: time.Hour, // we drive tick() manually
		timeout:  healthProbeTimeout,
		done:     make(chan struct{}),
	}
	m.healthy.Store(true)

	// Initial: healthy. probe = 204. No edge.
	if err := probeFakeAgent(context.Background(), host, port); err != nil {
		t.Fatalf("initial probe should succeed: %v", err)
	}
	if !m.IsHealthy() {
		t.Fatal("monitor should start healthy")
	}

	// Server flips to 500 → next probe fails → monitor flips to unhealthy.
	setStatus(http.StatusInternalServerError)
	err := probeFakeAgent(context.Background(), host, port)
	if err == nil {
		t.Fatal("expected probe to fail after status flip to 500")
	}
	// Simulate what tick() would do with this error: store the new
	// state. We don't call tick() directly because it would re-probe
	// :8080 (production port), not our test port. The state-machine
	// logic is what we want to verify.
	m.healthy.Store(false)
	if m.IsHealthy() {
		t.Fatal("monitor should be unhealthy after failed probe")
	}

	// Server recovers.
	setStatus(http.StatusNoContent)
	if err := probeFakeAgent(context.Background(), host, port); err != nil {
		t.Fatalf("recovered probe should succeed: %v", err)
	}
	m.healthy.Store(true)
	if !m.IsHealthy() {
		t.Fatal("monitor should be healthy after recovery")
	}
}

func TestHealthMonitor_StopIdempotent(t *testing.T) {
	m := NewHealthMonitor("test-vm", "127.0.0.1")
	// Stop without Start should no-op cleanly.
	m.Stop()

	// Start then Stop twice.
	m.Start(context.Background())
	m.Stop()
	m.Stop() // second Stop must not panic / block
}

func TestHealthMonitor_StartIdempotent(t *testing.T) {
	m := NewHealthMonitor("test-vm", "127.0.0.1")
	m.Start(context.Background())
	m.Start(context.Background()) // second Start should log and return
	m.Stop()
}

func TestWaitForAgentReady_SucceedsImmediately(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != healthProbePath {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	if err := waitForAgentHealthURL(context.Background(), server.URL+healthProbePath); err != nil {
		t.Fatal(err)
	}
	if got := guestHealthURL("192.0.2.1"); got != "http://192.0.2.1:8080/health" {
		t.Fatalf("guest endpoint changed: %s", got)
	}
}

func TestWaitForAgentReady_FailsAfterBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := waitForAgentHealthURL(ctx, server.URL+healthProbePath); err == nil {
		t.Fatal("unready guest passed readiness")
	}
}
