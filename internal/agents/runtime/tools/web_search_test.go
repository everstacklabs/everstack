package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebSearchHandler_EmptyQuery(t *testing.T) {
	h := &WebSearchHandler{APIKey: "test-key", HTTPClient: http.DefaultClient}
	_, err := h.Execute(context.Background(), map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "query is required") {
		t.Fatalf("expected 'query is required' error, got: %v", err)
	}
}

func TestWebSearchHandler_FormatResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("q"); got != "golang testing" {
			t.Errorf("expected q=golang+testing, got %q", got)
		}
		resp := map[string]interface{}{
			"web": map[string]interface{}{
				"results": []map[string]interface{}{
					{"title": "Go Testing", "url": "https://go.dev/testing", "description": "Official Go testing docs."},
					{"title": "Go by Example", "url": "https://gobyexample.com/testing", "description": "Testing examples."},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	h := &WebSearchHandler{
		APIKey:     "test-key",
		HTTPClient: srv.Client(),
	}
	// Override the URL by using a custom transport that redirects to the test server
	origExec := h.Execute
	_ = origExec

	// Instead, create a handler that uses the test server URL directly.
	// We can do this by providing a custom RoundTripper.
	h.HTTPClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			req.URL.Scheme = "http"
			req.URL.Host = strings.TrimPrefix(srv.URL, "http://")
			return http.DefaultTransport.RoundTrip(req)
		}),
	}

	result, err := h.Execute(context.Background(), map[string]interface{}{
		"query": "golang testing",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(result, "Go Testing") {
		t.Errorf("result should contain 'Go Testing', got: %s", result)
	}
	if !strings.Contains(result, "https://go.dev/testing") {
		t.Errorf("result should contain URL, got: %s", result)
	}
	if !strings.Contains(result, "Found 2 results") {
		t.Errorf("result should contain 'Found 2 results', got: %s", result)
	}
}

func TestWebSearchHandler_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, "rate limited")
	}))
	defer srv.Close()

	h := &WebSearchHandler{
		APIKey: "test-key",
		HTTPClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				req.URL.Scheme = "http"
				req.URL.Host = strings.TrimPrefix(srv.URL, "http://")
				return http.DefaultTransport.RoundTrip(req)
			}),
		},
	}

	result, err := h.Execute(context.Background(), map[string]interface{}{
		"query": "test",
	})
	if err != nil {
		t.Fatalf("unexpected error (should return graceful message): %v", err)
	}
	if !strings.Contains(result, "429") {
		t.Errorf("result should contain status code 429, got: %s", result)
	}
}

func TestWebSearchHandler_MaxResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := r.URL.Query().Get("count")
		if count != "3" {
			t.Errorf("expected count=3, got %q", count)
		}
		resp := map[string]interface{}{
			"web": map[string]interface{}{
				"results": []map[string]interface{}{
					{"title": "Result 1", "url": "https://example.com/1", "description": "First."},
					{"title": "Result 2", "url": "https://example.com/2", "description": "Second."},
					{"title": "Result 3", "url": "https://example.com/3", "description": "Third."},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	h := &WebSearchHandler{
		APIKey: "test-key",
		HTTPClient: &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				req.URL.Scheme = "http"
				req.URL.Host = strings.TrimPrefix(srv.URL, "http://")
				return http.DefaultTransport.RoundTrip(req)
			}),
		},
	}

	result, err := h.Execute(context.Background(), map[string]interface{}{
		"query":       "test query",
		"max_results": float64(3),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(result, "Found 3 results") {
		t.Errorf("result should contain 'Found 3 results', got: %s", result)
	}
}

// roundTripFunc is a helper to create http.RoundTripper from a function.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
