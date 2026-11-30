package executors

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

func httpNode(url string) *engine.GraphNode {
	return &engine.GraphNode{ID: "n", Type: "httpRequest", Config: map[string]interface{}{
		"url": url, "method": "POST", "body": "t={{ .input }} n={{name}}",
	}}
}

func TestHTTPRequestReachesPrivateAddressWhenGuardOff(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(false)
	t.Cleanup(restore)

	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	ec := engine.NewExecutionContext()
	ec.SetVariable("name", "Ada")
	res := (&HTTPRequestExecutor{}).Execute(context.Background(), httpNode(srv.URL), ec)
	if res.Error != nil {
		t.Fatalf("self-hosted request to loopback failed: %v", res.Error)
	}
	if want := "t={{ .input }} n=Ada"; gotBody != want {
		t.Fatalf("body = %q, want %q", gotBody, want)
	}
}

func TestHTTPRequestBlocksPrivateAddressWhenPublicOnly(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(true)
	t.Cleanup(restore)

	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	t.Cleanup(srv.Close)

	for _, url := range []string{srv.URL, "http://169.254.169.254/latest/meta-data/", "http://10.43.0.1/"} {
		res := (&HTTPRequestExecutor{}).Execute(context.Background(), httpNode(url), engine.NewExecutionContext())
		if res.Error == nil || !errors.Is(res.Error, outboundguard.ErrBlocked) {
			t.Fatalf("%s: want outboundguard.ErrBlocked, got %v", url, res.Error)
		}
	}
	if hit {
		t.Fatal("guarded request reached the loopback server")
	}
}

func TestWebhookBlocksPrivateAddressWhenPublicOnly(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(true)
	t.Cleanup(restore)

	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	t.Cleanup(srv.Close)

	node := &engine.GraphNode{ID: "w", Type: "webhook", Config: map[string]interface{}{
		"url": srv.URL, "method": "POST", "retries": float64(1),
	}}
	res := (&WebhookExecutor{}).Execute(context.Background(), node, engine.NewExecutionContext())
	if res.Error == nil || !errors.Is(res.Error, outboundguard.ErrBlocked) {
		t.Fatalf("want outboundguard.ErrBlocked, got %v", res.Error)
	}
	if hit {
		t.Fatal("guarded webhook reached the loopback server")
	}
}

func TestHTTPRequestCapsResponseSize(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(false)
	t.Cleanup(restore)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 1<<20)
		for i := 0; i <= maxHTTPNodeResponseBytes>>20; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)

	res := (&HTTPRequestExecutor{}).Execute(context.Background(), httpNode(srv.URL), engine.NewExecutionContext())
	if res.Error == nil || !strings.Contains(res.Error.Error(), "exceeds") {
		t.Fatalf("want size-cap error, got %v", res.Error)
	}
}

// On 2026-11-29 a tenant pointed httpRequest nodes at the production node's
// own public address to reach the host's ports and the staff console from
// inside the cluster. With the platform's addresses declared, none of it is
// reachable.
func TestHTTPRequestCannotReachPlatformAddresses(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(true)
	t.Cleanup(restore)
	own, err := outboundguard.ParseOwnAddresses("192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(outboundguard.SetOwnAddressesForTest(own))

	for _, url := range []string{
		"http://192.0.2.10:8089/debug/version",
		"http://192.0.2.10:6443/",
		"http://192.0.2.10:10250/",
		"http://192.0.2.10:9091/",
		"http://192.0.2.10:2222/",
		"http://192.0.2.10:32468/healthz",
		"http://192.0.2.10/",
		"https://192.0.2.10/sources/prod/healthz",
	} {
		res := (&HTTPRequestExecutor{}).Execute(context.Background(), httpNode(url), engine.NewExecutionContext())
		if res.Error == nil || !errors.Is(res.Error, outboundguard.ErrBlocked) {
			t.Fatalf("%s: want outboundguard.ErrBlocked, got %v", url, res.Error)
		}
	}
}
