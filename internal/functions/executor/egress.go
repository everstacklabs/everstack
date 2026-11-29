package executor

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/everstacklabs/everstack/internal/providers/httpclient"
)

// maxFunctionResponseBytes caps how much of a webhook or proxy response a
// function call reads into memory.
const maxFunctionResponseBytes = 10 << 20

// newFunctionEgressClient returns the client webhook and proxy functions call
// out through. Their destinations are tenant-supplied, so the transport is the
// provider egress guard: on a gateway that serves more than one tenant it only
// dials public addresses (not loopback, cluster services, peer pods or the
// metadata address), checks every redirect hop and ignores environment
// proxies. Self-hosted gateways keep reaching private addresses.
func newFunctionEgressClient(timeout time.Duration) *http.Client {
	client := httpclient.NewEgressClient(timeout)
	if t, ok := client.Transport.(*http.Transport); ok {
		t.MaxIdleConns = 100
		t.MaxIdleConnsPerHost = 10
	}
	return client
}

// readFunctionResponse reads a response body, failing instead of silently
// truncating when it exceeds maxFunctionResponseBytes.
func readFunctionResponse(body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxFunctionResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFunctionResponseBytes {
		return nil, fmt.Errorf("response exceeds %d MiB", maxFunctionResponseBytes>>20)
	}
	return data, nil
}
