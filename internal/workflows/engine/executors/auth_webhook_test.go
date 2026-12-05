package executors

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

func authWebhookNode(url string) *engine.GraphNode {
	return &engine.GraphNode{ID: "a", Type: "auth", Config: map[string]interface{}{
		"mode": "webhook", "webhookUrl": url,
	}}
}

func authWebhookContext() *engine.ExecutionContext {
	ec := engine.NewExecutionContext()
	ec.Metadata["Authorization"] = "Bearer tok"
	return ec
}

func TestAuthWebhookBlocksPrivateAddressWhenPublicOnly(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(true)
	t.Cleanup(restore)

	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	t.Cleanup(srv.Close)

	for _, url := range []string{srv.URL, "http://169.254.169.254/latest/meta-data/", "http://10.43.0.1/"} {
		ec := authWebhookContext()
		res := (&AuthExecutor{}).Execute(context.Background(), authWebhookNode(url), ec)
		if res.Error == nil || !errors.Is(res.Error, outboundguard.ErrBlocked) {
			t.Fatalf("%s: want outboundguard.ErrBlocked, got %v", url, res.Error)
		}
		if ec.Authenticated {
			t.Fatalf("%s: blocked webhook must not authenticate", url)
		}
	}
	if hit {
		t.Fatal("guarded auth webhook reached the loopback server")
	}
}

func TestAuthWebhookReachesPrivateAddressWhenGuardOff(t *testing.T) {
	restore := httpclient.SetPublicEndpointsForTest(false)
	t.Cleanup(restore)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"authenticated":true,"user":{"id":"u1"}}`))
	}))
	t.Cleanup(srv.Close)

	ec := authWebhookContext()
	res := (&AuthExecutor{}).Execute(context.Background(), authWebhookNode(srv.URL), ec)
	if res.Error != nil {
		t.Fatalf("self-hosted auth webhook to loopback failed: %v", res.Error)
	}
	if !ec.Authenticated {
		t.Fatal("auth webhook returned authenticated=true but context is not authenticated")
	}
}
