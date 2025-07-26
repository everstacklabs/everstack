package correlation

import (
	"bytes"
	"io"
	"log"
	"net/http"
)

// DebugTransport wraps an http.RoundTripper and logs the request and response
type DebugTransport struct {
	Base http.RoundTripper
}

// RoundTrip implements the http.RoundTripper interface
func (t *DebugTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Log the request URL and method
	log.Printf("DEBUG_TRANSPORT: Outgoing HTTP request: %s %s", req.Method, req.URL.String())

	// If this is a token endpoint request, log more details
	if req.URL.Path == "/oauth/v2/token" {
		// Clone the request body so we can read it
		var bodyBytes []byte
		if req.Body != nil {
			bodyBytes, _ = io.ReadAll(req.Body)
			// Restore the body for the actual request
			req.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
		}

		// Log the request body
		log.Printf("DEBUG_TRANSPORT: Token request details: %s %s\nBody: %s", 
			req.Method, req.URL.String(), string(bodyBytes))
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

		// Log the response
		log.Printf("DEBUG_TRANSPORT: Token response details: Status %d\nBody: %s", 
			resp.StatusCode, string(bodyBytes))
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
