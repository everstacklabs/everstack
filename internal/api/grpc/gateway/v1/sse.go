package v1

import (
	"net/http"
	"strings"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// Optional: expose an SSE streaming handler that uses the same router.
// Mount this under an HTTP mux when you want SSE streaming.
func (s *Server) SSEChatHandler() (string, http.Handler) {
	if s.router == nil {
		s.bootstrapFromConfig()
	}
	path := "/v1/chat/stream"
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Server-side gate for streaming
		if s.feat != nil && !s.feat.Gateway.EnableStreaming {
			http.Error(w, "streaming is disabled by server policy", http.StatusPreconditionFailed)
			return
		}
		msg := strings.TrimSpace(r.URL.Query().Get("message"))
		if msg == "" {
			msg = "Hello"
		}
		model := s.defaultModel()
		if model == "" {
			http.Error(w, "no default model configured - please configure a default provider", http.StatusPreconditionFailed)
			return
		}
		sender := gw.NewSSEStreamSender(w)
		req := gw.ChatCompletionRequest{Model: model, Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text(msg))}, Stream: true}
		_ = gw.HandleChatStream(r.Context(), s.router, req, func(c gw.ChatResponseChunk) error { return sender.Send(&c) })
	})
	return path, h
}
