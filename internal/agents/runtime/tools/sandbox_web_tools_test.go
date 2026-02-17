package tools

import (
	"net/http"
	"testing"
)

func TestSandboxWebSearchHandler_Name(t *testing.T) {
	t.Parallel()

	ctx := &SandboxSessionContext{
		BraveAPIKey: "test-key",
		HTTPClient:  http.DefaultClient,
	}
	h := newSandboxWebSearchHandler(ctx)
	if got := h.Name(); got != "sandbox_web_search" {
		t.Fatalf("Name() = %q, want %q", got, "sandbox_web_search")
	}
}

func TestSandboxWebFetchHandler_Name(t *testing.T) {
	t.Parallel()

	ctx := &SandboxSessionContext{
		HTTPClient: http.DefaultClient,
	}
	h := newSandboxWebFetchHandler(ctx)
	if got := h.Name(); got != "sandbox_web_fetch" {
		t.Fatalf("Name() = %q, want %q", got, "sandbox_web_fetch")
	}
}

func TestSandboxWebSearchHandler_Definition(t *testing.T) {
	t.Parallel()

	ctx := &SandboxSessionContext{
		BraveAPIKey: "test-key",
		HTTPClient:  http.DefaultClient,
	}
	h := newSandboxWebSearchHandler(ctx)
	def := h.Definition()

	if def.Function.Name != "sandbox_web_search" {
		t.Fatalf("Definition().Function.Name = %q, want %q", def.Function.Name, "sandbox_web_search")
	}
	if def.Type != "function" {
		t.Fatalf("Definition().Type = %q, want %q", def.Type, "function")
	}

	params, ok := def.Function.Parameters["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("Definition() parameters missing properties")
	}
	if _, ok := params["query"]; !ok {
		t.Fatal("Definition() missing query parameter")
	}
}

func TestSandboxWebFetchHandler_Definition(t *testing.T) {
	t.Parallel()

	ctx := &SandboxSessionContext{
		HTTPClient: http.DefaultClient,
	}
	h := newSandboxWebFetchHandler(ctx)
	def := h.Definition()

	if def.Function.Name != "sandbox_web_fetch" {
		t.Fatalf("Definition().Function.Name = %q, want %q", def.Function.Name, "sandbox_web_fetch")
	}
	if def.Type != "function" {
		t.Fatalf("Definition().Type = %q, want %q", def.Type, "function")
	}

	params, ok := def.Function.Parameters["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("Definition() parameters missing properties")
	}
	if _, ok := params["url"]; !ok {
		t.Fatal("Definition() missing url parameter")
	}
}

func TestSandboxWebFetchHandler_NilHTTPClient(t *testing.T) {
	t.Parallel()

	ctx := &SandboxSessionContext{
		HTTPClient: nil,
	}
	h := newSandboxWebFetchHandler(ctx)
	// Should use http.DefaultClient when nil
	if h.inner.HTTPClient == nil {
		t.Fatal("expected non-nil HTTPClient when SandboxSessionContext.HTTPClient is nil")
	}
}
