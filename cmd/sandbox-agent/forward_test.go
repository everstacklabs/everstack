package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestForwardValidation(t *testing.T) {
	setAgentToken("test-token")
	t.Cleanup(func() { agentToken.Store(nil) })
	handler := authMiddleware(handleForward(t.Context(), func() string {
		t.Fatal("invalid request attempted to dial")
		return ""
	}, make(chan struct{}, maxForwards)))
	for _, tc := range []struct {
		query string
		token string
		want  int
	}{
		{"port=3000", "", 401},
		{"port=8080", "test-token", 403},
		{"port=0", "test-token", 400},
		{"port=65536", "test-token", 400},
		{"port=-1", "test-token", 400},
		{"port=abc", "test-token", 400},
		{"port=3000&host=example.com", "test-token", 400},
		{"port=3000&port=3001", "test-token", 400},
		{"port=3000&bad=%ZZ", "test-token", 400},
		{"", "test-token", 400},
	} {
		t.Run(tc.query, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/forward?"+tc.query, nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestForwardLoopbackAndGuestAddress(t *testing.T) {
	for _, tc := range []struct {
		bind string
		both bool
	}{
		{bind: "127.0.0.1"},
		{bind: "::1"},
		{bind: "127.0.0.1", both: true},
	} {
		t.Run(fmt.Sprintf("%s/guest=%t", tc.bind, tc.both), func(t *testing.T) {
			l, err := net.Listen("tcp", net.JoinHostPort(tc.bind, "0"))
			if err != nil && tc.bind == "::1" {
				t.Skipf("IPv6 loopback unavailable: %v", err)
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = l.Close() })
			port := l.Addr().(*net.TCPAddr).Port
			forwardReply(l, "loopback")
			want := "loopback"
			guestIP := ""
			if tc.both {
				// Use a second local address for the injected eth0 address
				// so CI does not need to configure a network interface.
				guestIP = "::1"
				guest, err := net.Listen("tcp6", net.JoinHostPort(guestIP, strconv.Itoa(port)))
				if err != nil {
					t.Skipf("second local address unavailable: %v", err)
				}
				t.Cleanup(func() { _ = guest.Close() })
				forwardReply(guest, "guest IP")
				want = "guest IP"
			}
			srv := httptest.NewServer(handleForward(t.Context(), func() string { return guestIP }, make(chan struct{}, maxForwards)))
			t.Cleanup(srv.Close)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/forward?port="+strconv.Itoa(port), nil)
			if err != nil {
				t.Fatal(err)
			}
			conn := websocket.NetConn(ctx, ws, websocket.MessageBinary)
			defer conn.Close()
			if _, err := io.WriteString(conn, "request"); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, len(want))
			if _, err := io.ReadFull(conn, got); err != nil || string(got) != want {
				t.Fatalf("response = %q, %v, want %q", got, err, want)
			}
		})
	}
}

func forwardReply(l net.Listener, response string) {
	go func() {
		conn, err := l.Accept()
		if err == nil {
			defer conn.Close()
			if _, err := io.ReadFull(conn, make([]byte, len("request"))); err == nil {
				_, _ = io.WriteString(conn, response)
			}
		}
	}()
}

func TestForwardCapAndFailedDialRelease(t *testing.T) {
	slots := make(chan struct{}, maxForwards)
	for range cap(slots) {
		slots <- struct{}{}
	}
	handler := handleForward(t.Context(), func() string { return "" }, slots)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	req := httptest.NewRequest(http.MethodGet, "/forward?port="+strconv.Itoa(port), nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("at capacity got %d, want 503", rec.Code)
	}
	<-slots
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway || strings.TrimSpace(rec.Body.String()) != fmt.Sprintf(`{"error":"nothing listening on port %d"}`, port) {
		t.Fatalf("failed dial returned %d: %s", rec.Code, rec.Body)
	}
	if len(slots) != cap(slots)-1 {
		t.Fatal("failed dial leaked its slot")
	}
}
