package gateway

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

const appLabel = "app-1234567890abcdef1234567890abcdef"

func TestAppIngress(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "user=ok" || r.Header.Get("Authorization") != "Bearer app" || r.Header.Get("X-Forwarded-Proto") != "https" || (r.Host != appLabel+".preview.test" && r.Host != "shop.example.com") {
			t.Errorf("bad app request %q: %+v", r.Host, r.Header)
		}
		w.Header().Add("Set-Cookie", "local=value; Path=/; Secure")
		w.Header().Add("Set-Cookie", "shared=value; Domain=preview.test")
		fmt.Fprint(w, "app "+r.Method+" "+r.URL.RequestURI())
	}))
	defer upstream.Close()
	mapping := testPreviewMapping(upstream.URL)
	g, err := New(Config{PublicPreviewOnly: true, BaseDomain: "preview.test", PreviewSigner: newTestPreviewSigner(t)}, NewSimpleLookup(func(context.Context, string) (*sandbox.PortMapping, error) { return mapping, nil }, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := g.buildMiddlewareChain()
	send := func(method, host, path string, want int) string {
		if !strings.Contains(host, ".") {
			host += ".preview.test"
		}
		req := httptest.NewRequest(method, "https://"+host+path, nil)
		req.Header.Set("Cookie", "_sbxp_test=private; user=ok; _sbx_route=private")
		req.Header.Set("Authorization", "Bearer app")
		req.Header.Set("X-Forwarded-Proto", "http")
		req.Header.Set("Origin", "https://other.test")
		if method == "OPTIONS" {
			req.Header.Set("Access-Control-Request-Method", "POST")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		body, _ := io.ReadAll(rec.Result().Body)
		if rec.Code != want {
			t.Errorf("%s %s: got %d %s, want %d", host, path, rec.Code, body, want)
		}
		if want == 200 && strings.Join(rec.Header().Values("Set-Cookie"), ",") != "local=value; Path=/; Secure" {
			t.Errorf("unexpected app cookies %v", rec.Header().Values("Set-Cookie"))
		}
		return string(body)
	}
	send("GET", appLabel, "/", 401)
	g.config.AppLookup = func(ctx context.Context, label string) (*sandbox.PortMapping, error) {
		if label != appLabel && label != "shop.example.com" {
			return nil, sql.ErrNoRows
		}
		m := *mapping
		m.Subdomain = label
		return &m, nil
	}
	g.Proxy().SetPortDialer(testPortDialer(func(ctx context.Context, id string, port int) (net.Conn, error) {
		if id != mapping.SandboxID || port != mapping.Port {
			t.Fatal("wrong guest")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}))
	for _, m := range []string{"GET", "OPTIONS"} {
		for _, p := range []string{"/healthz", "/wh/hello", "/a/b?x=y"} {
			if got := send(m, appLabel, p, 200); got != "app "+m+" "+p {
				t.Errorf("app swallowed: %q", got)
			}
		}
	}
	send("GET", "shop.example.com", "/healthz", 200)
	send("GET", "unknown.example.com", "/", 404)
	send("GET", "abc-3000", "/", 401)
	send("GET", "app-"+strings.Repeat("0", 32), "/", 404)
	g.SetTenantActiveFn(func(context.Context, string) bool { return false })
	send("GET", appLabel, "/", 403)
	g.SetTenantActiveFn(nil)
	g.Proxy().SetPortDialer(testPortDialer(func(context.Context, string, int) (net.Conn, error) { return nil, sandbox.ErrPortForwardUnsupported }))
	if body := send("GET", appLabel, "/", 502); strings.Contains(body, mapping.SandboxID) {
		t.Fatal("internal details returned")
	}
}

func TestHostingOverviewAppIngress(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/error" {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	}))
	defer upstream.Close()
	mapping := testPreviewMapping(upstream.URL)
	g, err := New(Config{PublicPreviewOnly: true, BaseDomain: "preview.test", PreviewSigner: newTestPreviewSigner(t)}, NewSimpleLookup(func(context.Context, string) (*sandbox.PortMapping, error) { return mapping, nil }, nil), nil, nil)
	require.NoError(t, err)
	g.config.AppLookup = func(_ context.Context, label string) (*sandbox.PortMapping, error) {
		m := *mapping
		m.Subdomain = label
		m.HostingPlacementID = "site"
		switch label {
		case appLabel:
			m.SandboxID = "main"
		case "shop.example.com":
			m.SandboxID = "peer"
		case "unplaced.example.com":
			m.HostingPlacementID = ""
		default:
			return nil, sql.ErrNoRows
		}
		return &m, nil
	}
	var targets []string
	g.Proxy().SetPortDialer(testPortDialer(func(ctx context.Context, id string, _ int) (net.Conn, error) {
		targets = append(targets, id)
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream.Listener.Addr().String())
	}))
	handler := g.buildMiddlewareChain()
	call := func(host, path string, want int) {
		t.Helper()
		req := httptest.NewRequest("GET", "https://"+host+path, nil)
		req.Header.Set("X-Tenant-ID", "other")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		require.Equal(t, want, res.Code)
	}
	normal := &fakeTraffic{}
	g.Proxy().SetTrafficRecorder(normal)
	var statuses []int
	g.Proxy().SetAppTrafficRecorder(func(tenant, placement string, started time.Time, duration time.Duration, status int) {
		require.Equal(t, mapping.TenantID, tenant)
		require.Equal(t, "site", placement)
		require.False(t, started.IsZero())
		require.Positive(t, duration)
		statuses = append(statuses, status)
	})
	call(appLabel+".preview.test", "/", 204)
	call("shop.example.com", "/error", 503)
	require.Equal(t, []string{"main", "peer"}, targets)
	call("unknown.example.com", "/", 404)
	call("unplaced.example.com", "/", 204)
	g.Proxy().SetPortDialer(testPortDialer(func(context.Context, string, int) (net.Conn, error) { return nil, context.DeadlineExceeded }))
	call(appLabel+".preview.test", "/", 502)
	require.Equal(t, []int{204, 503, 504}, statuses)
	require.Equal(t, []int{204, 503, 204, 502}, normal.statuses())

	// The client disconnected before the proxy could deliver a response.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequestWithContext(ctx, "GET", "https://"+appLabel+".preview.test/", nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)
	require.Equal(t, []int{204, 503, 504, 499}, statuses)
}
