package tools

import (
	"context"
	"net/http"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// ============================================================================
// sandbox_web_search — web search (sandbox-gated wrapper)
// ============================================================================

type sandboxWebSearchHandler struct {
	ctx   *SandboxSessionContext
	inner *WebSearchHandler
}

func (h *sandboxWebSearchHandler) Name() string { return "sandbox_web_search" }

func (h *sandboxWebSearchHandler) wireEmitter(emitter *agentrt.Emitter) {
	h.ctx.Emitter = emitter
}

func (h *sandboxWebSearchHandler) Definition() gw.ToolDefinition {
	def := h.inner.Definition()
	def.Function.Name = "sandbox_web_search"
	def.Function.Description = "Search the web for current information, documentation, tutorials, or solutions. Returns titles, URLs, and snippets from top results."
	return def
}

func (h *sandboxWebSearchHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	return h.inner.Execute(ctx, args)
}

// newSandboxWebSearchHandler creates a sandbox-gated web search handler.
func newSandboxWebSearchHandler(ctx *SandboxSessionContext) *sandboxWebSearchHandler {
	return &sandboxWebSearchHandler{
		ctx: ctx,
		inner: &WebSearchHandler{
			APIKey:     ctx.BraveAPIKey,
			HTTPClient: ctx.HTTPClient,
		},
	}
}

// ============================================================================
// sandbox_web_fetch — web page fetch (sandbox-gated wrapper)
// ============================================================================

type sandboxWebFetchHandler struct {
	ctx   *SandboxSessionContext
	inner *WebFetchHandler
}

func (h *sandboxWebFetchHandler) Name() string { return "sandbox_web_fetch" }

func (h *sandboxWebFetchHandler) wireEmitter(emitter *agentrt.Emitter) {
	h.ctx.Emitter = emitter
}

func (h *sandboxWebFetchHandler) Definition() gw.ToolDefinition {
	def := h.inner.Definition()
	def.Function.Name = "sandbox_web_fetch"
	def.Function.Description = "Fetch a web page and extract its text content. Use after sandbox_web_search to read full documentation or articles."
	return def
}

func (h *sandboxWebFetchHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	return h.inner.Execute(ctx, args)
}

// newSandboxWebFetchHandler creates a sandbox-gated web fetch handler.
func newSandboxWebFetchHandler(ctx *SandboxSessionContext) *sandboxWebFetchHandler {
	httpClient := ctx.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &sandboxWebFetchHandler{
		ctx: ctx,
		inner: &WebFetchHandler{
			HTTPClient: httpClient,
		},
	}
}
