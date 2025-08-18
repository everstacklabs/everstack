package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// StreamSender wraps Connect's stream to send ChatResponseChunk items.
type StreamSender interface {
	Send(*ChatResponseChunk) error
}

// StreamChat handles streaming chat chunks via Connect streaming response.
func StreamChat(ctx context.Context, sender StreamSender, providerChat func(ctx context.Context, onChunk func(ChatResponseChunk) error) error) error {
	return providerChat(ctx, func(chunk ChatResponseChunk) error {
		return sender.Send(&chunk)
	})
}

// WithStreamHeaders sets standard streaming headers for SSE-like responses.
func WithStreamHeaders(header http.Header) {
	header.Set("Cache-Control", "no-cache, no-transform")
	header.Set("Connection", "keep-alive")
	header.Set("Content-Type", "application/json; charset=utf-8")
}

// SSEStreamSender implements StreamSender by emitting JSON-encoded SSE events.
type SSEStreamSender struct {
	w   http.ResponseWriter
	enc *json.Encoder
}

// NewSSEStreamSender configures headers and returns an SSE sender.
func NewSSEStreamSender(w http.ResponseWriter) *SSEStreamSender {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	return &SSEStreamSender{w: w, enc: json.NewEncoder(w)}
}

func (s *SSEStreamSender) Send(chunk *ChatResponseChunk) error {
	// SSE format: data: <json>\n\n
	if _, err := s.w.Write([]byte("data: ")); err != nil {
		return err
	}
	if err := s.enc.Encode(chunk); err != nil {
		return err
	}
	if _, err := s.w.Write([]byte("\n")); err != nil {
		return err
	}
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}

// ChatStreamGenerator exposes provider streaming as a channel-based generator.
// The returned channel is closed when the stream ends. Any terminal error is
// sent on errCh after the data channel closes. Call cancel() to stop early.
func ChatStreamGenerator(ctx context.Context, router *Router, req ChatCompletionRequest) (<-chan ChatResponseChunk, <-chan error, context.CancelFunc) {
	out := make(chan ChatResponseChunk, 8)
	errCh := make(chan error, 1)
	ctx, cancel := context.WithCancel(ctx)

	go func() {
		defer close(out)
		defer close(errCh)
		provider, _, err := router.Resolve(req.Model)
		if err != nil {
			errCh <- err
			return
		}
		err = provider.ChatStream(ctx, req, func(chunk ChatResponseChunk) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case out <- chunk:
				return nil
			}
		})
		// Avoid blocking if nobody is listening; drop after timeout
		select {
		case errCh <- err:
		case <-time.After(100 * time.Millisecond):
		}
	}()

	return out, errCh, cancel
}
