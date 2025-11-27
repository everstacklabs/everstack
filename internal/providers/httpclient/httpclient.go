package httpclient

import (
	"net"
	"net/http"
	"sync"
	"time"
)

var (
	defaultClient     *http.Client
	defaultClientOnce sync.Once
)

// Default returns a shared HTTP client with a tuned Transport suitable for
// high-QPS, low-latency provider requests. The client Timeout is left at zero
// so long-lived streaming requests are not forcibly terminated. Callers should
// apply per-request context timeouts for unary operations.
func Default() *http.Client {
	defaultClientOnce.Do(func() {
		tr := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 60 * time.Second}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          512,
			MaxIdleConnsPerHost:   128,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   3 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			DisableCompression:    false,
		}
		defaultClient = &http.Client{Transport: tr}
	})
	return defaultClient
}
