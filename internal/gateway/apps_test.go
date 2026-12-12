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
