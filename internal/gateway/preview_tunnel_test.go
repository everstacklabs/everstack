package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/previewtoken"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type testPortDialer func(context.Context, string, int) (net.Conn, error)

func (d testPortDialer) DialPort(ctx context.Context, id string, port int) (net.Conn, error) {
	return d(ctx, id, port)
}

const testPreviewHost = "abc-3000.preview.test"

func testPreviewCookie(t *testing.T, signer *previewtoken.Signer, mapping *sandbox.PortMapping) *http.Cookie {
	t.Helper()
	token := signTestPreviewToken(t, signer, previewtoken.Claims{
		SandboxID: mapping.SandboxID, TenantID: mapping.TenantID, Port: mapping.Port, Subdomain: mapping.Subdomain,
	})
	return &http.Cookie{Name: previewtoken.CookiePrefix + mapping.Subdomain, Value: token}
}

func TestOnlySignedSubdomainUsesTunnel(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer app-token" {
			t.Error("application Authorization header changed")
		}
		if r.Header.Get("Cookie") != "" {
			t.Error("preview cookie reached the application")
		}
		fmt.Fprint(w, "tunnel")
	}))
	defer app.Close()
	dnat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "dnat")
	}))
	defer dnat.Close()

	mapping := testPreviewMapping(dnat.URL)
	h := newTestProxyHandler(t, mapping)
	signer := newTestPreviewSigner(t)
	h.SetPreviewSigner(signer)
	var calls atomic.Int32
	h.SetPortDialer(testPortDialer(func(ctx context.Context, id string, port int) (net.Conn, error) {
		calls.Add(1)
		if id != mapping.SandboxID || port != mapping.Port {
			t.Errorf("unexpected tunnel sandbox %q port %d", id, port)
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", app.Listener.Addr().String())
	}))
	cookie := testPreviewCookie(t, signer, mapping)

	for _, tc := range []struct {
		name    string
		signed  bool
		byID    bool
		want    string
		tunnels int32
	}{
		{"signed subdomain", true, false, "tunnel", 1},
		{"unsigned subdomain", false, false, "dnat", 1},
		{"direct ID", true, true, "dnat", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "https://"+testPreviewHost+"/app", nil)
			req.Header.Set("Authorization", "Bearer app-token")
			if tc.signed {
				req.AddCookie(cookie)
			}
			rec := httptest.NewRecorder()
			if tc.byID {
				h.ServeByID(rec, req, mapping.SandboxID, "3000", "")
			} else {
				h.ServeSubdomain(rec, req, mapping.Subdomain)
			}
			if rec.Code != http.StatusOK || rec.Body.String() != tc.want || calls.Load() != tc.tunnels {
				t.Fatalf("received %d %q after %d tunnel calls", rec.Code, rec.Body.String(), calls.Load())
			}
		})
	}
}

func TestSignedSubdomainFallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"old runner or guest", fmt.Errorf("%w: %w", sandbox.ErrPortForwardUnsupported, status.Error(codes.Unimplemented, "old agent")), http.StatusNoContent},
		{"no guest IP", fmt.Errorf("%w: %w", sandbox.ErrPortForwardUnsupported, status.Error(codes.FailedPrecondition, "no guest IP")), http.StatusNoContent},
		{"unavailable", status.Error(codes.Unavailable, "transport failed"), http.StatusBadGateway},
		{"nothing listening", &sandbox.PortNotListeningError{Port: 3000}, http.StatusBadGateway},
		{"authorization failure", status.Error(codes.PermissionDenied, "permission denied"), http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fallbackCalls, tunnelCalls atomic.Int32
			dnat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallbackCalls.Add(1)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer dnat.Close()
			mapping := testPreviewMapping(dnat.URL)
			h := newTestProxyHandler(t, mapping)
			signer := newTestPreviewSigner(t)
			h.SetPreviewSigner(signer)
			h.SetPortDialer(testPortDialer(func(context.Context, string, int) (net.Conn, error) {
				tunnelCalls.Add(1)
				return nil, tc.err
			}))
			req := httptest.NewRequest(http.MethodGet, "https://"+testPreviewHost+"/", nil)
			req.AddCookie(testPreviewCookie(t, signer, mapping))
			rec := httptest.NewRecorder()
			h.ServeSubdomain(rec, req, mapping.Subdomain)
			var wantFallback int32
			if tc.want == http.StatusNoContent {
				wantFallback = 1
			}
			if rec.Code != tc.want || fallbackCalls.Load() != wantFallback || tunnelCalls.Load() != 1 {
				t.Fatalf("status = %d, tunnel calls = %d, fallback calls = %d", rec.Code, tunnelCalls.Load(), fallbackCalls.Load())
			}
			var notListening *sandbox.PortNotListeningError
			if errors.As(tc.err, &notListening) && strings.TrimSpace(rec.Body.String()) != `{"error":"nothing is listening on port 3000 inside the sandbox"}` {
				t.Fatalf("guest error = %s", rec.Body)
			}
		})
	}
}

func testPreviewGateway(t *testing.T, app *httptest.Server) (*Gateway, *http.Cookie) {
	t.Helper()
	mapping := testPreviewMapping("http://127.0.0.1:1")
	signer := newTestPreviewSigner(t)
	gw, err := New(Config{PublicPreviewOnly: true, BaseDomain: "preview.test", PreviewSigner: signer},
		&fakePreviewLookup{mapping: mapping}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	gw.ctx, gw.cancel = context.WithCancel(t.Context())
	t.Cleanup(func() { _ = gw.Shutdown(context.Background()) })
	gw.Proxy().SetPortDialer(testPortDialer(func(ctx context.Context, _ string, _ int) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", app.Listener.Addr().String())
	}))
	return gw, testPreviewCookie(t, signer, mapping)
}

func TestSignedPreviewStreamsSSEBeforeAppFinishes(t *testing.T) {
	release := make(chan struct{})
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer app.Close()
	defer close(release)
	gw, cookie := testPreviewGateway(t, app)
	srv := httptest.NewServer(gw.buildMiddlewareChain())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = testPreviewHost
	req.AddCookie(cookie)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if resp.StatusCode != 200 || err != nil || line != "data: first\n" {
		t.Fatalf("SSE received %d %q, %v", resp.StatusCode, line, err)
	}
}

func TestSignedPreviewUpgradesAndClosesOnShutdown(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		conn := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)
		defer conn.Close()
		_, _ = io.Copy(conn, conn)
	}))
	defer app.Close()
	gw, cookie := testPreviewGateway(t, app)
	handler := gw.buildMiddlewareChain()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = testPreviewHost
		r.Header.Set("Connection", "keep-alive, Upgrade")
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/socket",
		&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie.String()}}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	if err := ws.Write(ctx, websocket.MessageBinary, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, got, err := ws.Read(ctx); err != nil || string(got) != "ping" {
		t.Fatalf("echo = %q, %v", got, err)
	}
	if err := gw.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("upgrade still open after shutdown: %v", err)
	}
}

func TestWebSocketUpgradeBypassesBodyLimit(t *testing.T) {
	for _, tc := range []struct {
		connection []string
		want       int
	}{
		{[]string{"keep-alive, Upgrade"}, 4},
		{[]string{"keep-alive", "UPGRADE"}, 4},
		{[]string{"keep-alive, not-an-upgrade"}, 1},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", strings.NewReader("body"))
		req.Header["Connection"] = tc.connection
		req.Header.Set("Upgrade", "websocket")
		handler := BodyLimitMiddleware(1)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if len(b) != tc.want {
				t.Errorf("connection %v read %d bytes, want %d", tc.connection, len(b), tc.want)
			}
		}))
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}
}
