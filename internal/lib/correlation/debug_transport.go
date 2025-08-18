package correlation

import (
	"bytes"
	"io"
	"net/http"
)

// DebugTransport wraps an http.RoundTripper and logs the request and response
type DebugTransport struct {
	Base http.RoundTripper
}

// RoundTrip implements the http.RoundTripper interface
func (t *DebugTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// If this is a token endpoint request, log more details
	if req.URL.Path == "/oauth/v2/token" {
		// Clone the request body so we can read it
		var bodyBytes []byte
		if req.Body != nil {
			bodyBytes, _ = io.ReadAll(req.Body)
			// Restore the body for the actual request
			req.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
		}
	}

	// Use the base transport to perform the request
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		return resp, err
	}

	// If this is a token endpoint response, log the response
	if req.URL.Path == "/oauth/v2/token" {
		// Clone the response body so we can read it
		var bodyBytes []byte
		if resp.Body != nil {
			bodyBytes, _ = io.ReadAll(resp.Body)
			// Restore the body for the actual response
			resp.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
		}
	}

	return resp, err
}

// NewDebugHTTPClient creates a new HTTP client that logs requests and responses
func NewDebugHTTPClient() *http.Client {
	return &http.Client{
		Transport: &DebugTransport{
			Base: http.DefaultTransport,
		},
	}
}

// roundTripperFunc implements http.RoundTripper for a function
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
