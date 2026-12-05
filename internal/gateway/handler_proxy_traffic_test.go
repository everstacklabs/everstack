package gateway

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeTraffic struct {
	mu   sync.Mutex
	seen []int
}

func (f *fakeTraffic) RecordIngress(tenantID, sandboxID string, port, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, status)
}

func (f *fakeTraffic) statuses() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.seen...)
}

func TestProxyCountsEachRequestWithItsStatus(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/boom":
			w.WriteHeader(http.StatusInternalServerError)
		case "/body":
			_, _ = w.Write([]byte("hi"))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer backend.Close()

	h := newTestProxyHandler(t, testPreviewMapping(backend.URL))
	rec := &fakeTraffic{}
	h.SetTrafficRecorder(rec)

	for _, path := range []string{"/", "/boom", "/body"} {
		w := httptest.NewRecorder()
		h.ServeSubdomain(w, httptest.NewRequest(http.MethodGet, "http://abc-3000.preview.test"+path, nil), "abc-3000")
	}
	got := rec.statuses()
	want := []int{204, 500, 200}
	if len(got) != len(want) {
		t.Fatalf("recorded %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("recorded %v, want %v", got, want)
		}
	}
}

// An upgraded connection must still be hijackable through the status writer.
func TestProxyCountsUpgradedConnections(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("backend hijack: %v", err)
			return
		}
		defer conn.Close()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: test\r\n\r\nhello")
		_ = brw.Flush()
	}))
	defer backend.Close()

	h := newTestProxyHandler(t, testPreviewMapping(backend.URL))
	rec := &fakeTraffic{}
	h.SetTrafficRecorder(rec)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeSubdomain(w, r, "abc-3000")
	}))
	defer front.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("GET / HTTP/1.1\r\nHost: abc-3000.preview.test\r\nConnection: Upgrade\r\nUpgrade: test\r\n\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", resp.StatusCode)
	}
	conn.Close()
	// The proxy returns, and records, once both sides of the tunnel close.
	deadline := time.Now().Add(3 * time.Second)
	for len(rec.statuses()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := rec.statuses(); len(got) != 1 || got[0] >= 400 {
		t.Fatalf("recorded %v, want one successful request", got)
	}
}
