package apppreview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

const testOrigin = "https://app-0123456789abcdef0123456789abcdef.apps.test"

func testReader(t *testing.T, h http.HandlerFunc) *originReader {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	r, err := newReader(testOrigin, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	})
	require.NoError(t, err)
	return r
}

func TestOriginBoundBeforeDial(t *testing.T) {
	never := func(context.Context) (net.Conn, error) {
		t.Fatal("unexpected dial")
		return nil, nil
	}
	for _, origin := range []string{"", "http://app-1.apps.test", "https://127.0.0.1:9222", testOrigin + "/", testOrigin + "?a", testOrigin + "#ref", "https://user@" + testOrigin[8:]} {
		_, err := newReader(origin, never)
		require.ErrorIs(t, err, errBlocked)
	}
	r, err := newReader(testOrigin, never)
	require.NoError(t, err)
	for _, target := range []string{
		"file:///etc/hosts", "blob:local", "ws://localhost:6080/", "http://[::1]/",
		"https://127.1/", "https://[::ffff:127.0.0.1]/", "http://169.254.169.254/",
		"https://kubernetes.default.svc/", "https://user:pw@" + testOrigin[8:] + "/",
		testOrigin + ":6432/", testOrigin + ".other/", testOrigin + "//elsewhere", testOrigin + "/%5c", testOrigin + "/%2fother",
		testOrigin + "/" + strings.Repeat("x", maxURL), "/relative", "//app.example",
	} {
		_, err := r.get(t.Context(), target, 1024)
		require.ErrorIs(t, err, errBlocked)
	}
	p := &pipe{ctx: t.Context(), reader: r, document: true, mainFrame: "main"}
	for _, bad := range []string{
		`{"requestId":"x","frameId":"main","resourceType":"Fetch","request":{"method":"POST","url":"` + testOrigin + `/"}}`,
		`{"requestId":"x","frameId":"main","resourceType":"WebSocket","request":{"method":"GET","url":"` + testOrigin + `/"}}`,
		`{"requestId":"x","frameId":"sub","resourceType":"Image","request":{"method":"GET","url":"` + testOrigin + `/"}}`,
		`{"requestId":"x","frameId":"main","resourceType":"Image","request":{"method":"GET","url":"https://other.test/"}}`,
	} {
		reply, err := p.respond(json.RawMessage(bad))
		require.NoError(t, err)
		require.IsType(t, proto.FetchFailRequest{}, reply)
	}
	require.Zero(t, r.requests)
}

func TestAnonymousReaderAndRedirectBudget(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://localhost:1")
	r := testReader(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != testOrigin[8:] || r.Header.Get("X-Forwarded-Proto") != "https" || r.Method != "GET" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Origin") != "" {
			t.Error("guest saw unexpected identity or authority")
		}
		switch r.URL.Path {
		case "/out":
			http.Redirect(w, r, "//private.test/", 302)
		case "/loop":
			http.Redirect(w, r, "/loop", 307)
		case "/login":
			http.Redirect(w, r, "https://secret:password@"+testOrigin[8:]+"/", 303)
		default:
			w.Header().Set("Set-Cookie", "secret=1")
			w.Header().Set("Refresh", "0;url=http://127.0.0.1")
			w.Header().Set("Content-Security-Policy", "default-src 'none'")
			w.Header().Set("Link", "<http://private.test>;rel=preload")
			fmt.Fprint(w, "public")
		}
	})
	for range 2 {
		res, err := r.get(t.Context(), testOrigin+"/", 512)
		require.NoError(t, err)
		var names []string
		for _, h := range res.response("id").ResponseHeaders {
			names = append(names, h.Name)
		}
		require.Equal(t, []string{"Content-Type", "X-Content-Type-Options", "Content-Security-Policy", "Content-Security-Policy"}, names)
	}
	for _, path := range []string{"/out", "/login"} {
		_, err := r.get(t.Context(), testOrigin+path, 512)
		require.ErrorIs(t, err, errBlocked)
	}
	for range maxRedirects - 2 {
		res, err := r.get(t.Context(), testOrigin+"/loop", 512)
		require.NoError(t, err)
		require.Equal(t, testOrigin+"/loop", res.location)
	}
	_, err := r.get(t.Context(), testOrigin+"/loop", 512)
	require.ErrorIs(t, err, errLimit)
}

func TestBoundedGuestResponse(t *testing.T) {
	r := testReader(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/disposition":
			w.Header().Set("Content-Disposition", "attachment; filename=forbidden")
		case "/compressed":
			w.Header().Set("Content-Encoding", "gzip")
		case "/headers":
			w.Header().Set("X-Fill", strings.Repeat("x", 32000))
		case "/chunked":
			w.(http.Flusher).Flush()
		}
		_, _ = io.WriteString(w, strings.Repeat("y", 1024))
	})
	for _, path := range []string{"/disposition", "/compressed", "/headers", "/chunked", "/oversize"} {
		_, err := r.get(t.Context(), testOrigin+path, 512)
		require.Error(t, err)
	}
	r.remaining.Store(400)
	_, err := r.get(t.Context(), testOrigin+"/chunked", 2048)
	require.Error(t, err)
	require.Zero(t, r.remaining.Load())
	_, err = r.get(t.Context(), testOrigin+"/", 2048)
	require.ErrorIs(t, err, errLimit)
	r.remaining.Store(10000)
	r.requests = maxRequests
	_, err = r.get(t.Context(), testOrigin+"/", 2048)
	require.ErrorIs(t, err, errLimit)
}

func TestResourceLimitsDenyFurtherRequestsWithoutLosingDocument(t *testing.T) {
	r := testReader(t, func(http.ResponseWriter, *http.Request) { t.Error("over-budget resource reached the guest") })
	p := &pipe{ctx: t.Context(), reader: r, mainFrame: "frame", document: true}
	resource := json.RawMessage(`{"requestId":"tile","frameId":"frame","resourceType":"Image","request":{"method":"GET","url":"` + testOrigin + `/tile"}}`)
	deny := func() {
		reply, err := p.respond(resource)
		require.NoError(t, err)
		require.IsType(t, proto.FetchFailRequest{}, reply)
		require.True(t, p.document)
	}
	p.paused = maxRequests
	deny()
	p.paused = 0
	r.requests = maxRequests
	deny()
	r.requests = 0
	r.remaining.Store(0)
	deny()
}

func TestPipeFailsClosed(t *testing.T) {
	for _, b := range []string{"not JSON\x00", `{"id":1,"error":{"message":"sensitive"}}` + "\x00", `{"id":1}`, strings.Repeat("x", 7<<20) + "\x00"} {
		rw := bytes.NewBufferString(b)
		p := newPipe(t.Context(), rw, nil)
		_, err := p.wait(1)
		require.ErrorIs(t, err, errCapture)
	}
	for _, event := range []string{"Target.attachedToTarget", "Page.fileChooserOpened", "Inspector.targetCrashed"} {
		rw := bytes.NewBufferString(`{"sessionId":"s","method":"` + event + `"}` + "\x00")
		p := newPipe(t.Context(), rw, nil)
		p.session = "s"
		_, err := p.wait(1)
		require.ErrorIs(t, err, errBlocked)
	}
}

func TestCancelUnblocksStuckRenderer(t *testing.T) {
	r := testReader(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	a, b := net.Pipe()
	defer b.Close()
	start := time.Now()
	_, _, err := Capture(ctx, testOrigin, "/", r.dial, func(context.Context) (io.ReadWriteCloser, error) { return a, nil })
	require.Error(t, err)
	require.Less(t, time.Since(start), 2*time.Second)
}
