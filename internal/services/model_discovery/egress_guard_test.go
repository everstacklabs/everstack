package model_discovery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/providers/httpclient"
)

// The discovery RPC takes a base URL straight from the request, so it needs
// the same guard as the provider path.
func TestOllamaDiscoveryCannotReachInternalAddress(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()
	defer httpclient.SetPublicEndpointsForTest(true)()

	_, _ = NewService().ListOllamaModels(context.Background(), srv.URL, "", "")

	if n := hits.Load(); n != 0 {
		t.Fatalf("internal server received %d requests", n)
	}
}
