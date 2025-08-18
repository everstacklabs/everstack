package middleware

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// WrapWithSSENegotiation wraps an http.Handler so that when the client sends
// Accept: text/event-stream, we:
//   - set stream=true in the JSON body (if present)
//   - set SSE headers on the response
//   - reframe each JSON line written by the downstream handler into an SSE event
//     as: "data: <json>\n\n"
//
// For non-SSE requests, the handler is passed through untouched.
func WrapWithSSENegotiation(next http.Handler) http.Handler {
	return WrapWithSSENegotiationWith(next, func(_ *http.Request) string { return "proto" })
}

// WrapWithSSENegotiationWith allows selecting an SSE chunk format per request.
// selectFormat should return a format key like "openai" or "proto".
func WrapWithSSENegotiationWith(next http.Handler, selectFormat func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Engage SSE if client explicitly requested streaming in body, even if Accept is missing
		streamWanted := false
		if r.Body != nil {
			bodyBytes, _ := io.ReadAll(r.Body)
			if len(bodyBytes) > 0 {
				var obj map[string]interface{}
				_ = json.Unmarshal(bodyBytes, &obj)
				if v, ok := obj["stream"].(bool); ok && v {
					streamWanted = true
				}
			}
			// restore body for downstream
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		}

		// Route selector may indicate SSE is desired (e.g., openai format)
		format := strings.ToLower(selectFormat(r))
		forceSSE := format != "proto"

		if !acceptsSSE(r.Header.Get("Accept")) && !streamWanted && !forceSSE {
			next.ServeHTTP(w, r)
			return
		}
		// ensure downstream sees SSE expectation
		r.Header.Set("Accept", "text/event-stream")

		// Prepare SSE response headers
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Accel-Buffering", "no")

		// Wrap ResponseWriter to transform newline-delimited JSON to SSE events
		sseW := &sseWriter{ResponseWriter: w, buf: make([]byte, 0, 4096), format: format}
		next.ServeHTTP(sseW, r)
		sseW.flushPending()
	})
}

func acceptsSSE(accept string) bool {
	return strings.Contains(strings.ToLower(accept), "text/event-stream")
}

// sseWriter wraps ResponseWriter and converts each JSON line into an SSE data event.
// It also reshapes grpc-gateway streaming JSON (with top-level {"result": {...}})
// into OpenAI-style chunk objects and emits a final [DONE] sentinel.
type sseWriter struct {
	http.ResponseWriter
	buf         []byte
	format      string
	wroteHeader bool
}

// Implement http.Flusher to avoid "Flush not supported" errors.
func (s *sseWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Swallow duplicate WriteHeader calls to prevent superfluous WriteHeader logs.
func (s *sseWriter) WriteHeader(status int) {
	if s.wroteHeader {
		return
	}
	s.wroteHeader = true
	// Enforce SSE headers at the moment of sending headers to the client,
	// so downstream handlers cannot override Content-Type.
	h := s.ResponseWriter.Header()
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	s.ResponseWriter.WriteHeader(status)
}

func (s *sseWriter) Write(p []byte) (int, error) {
	s.buf = append(s.buf, p...)
	reader := bufio.NewReader(bytes.NewReader(s.buf))
	var consumed int
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			// No full line available yet; keep buffered
			break
		}
		consumed += len(line)
		trimmed := strings.TrimSpace(string(line))
		if trimmed == "" {
			continue
		}
		// Normalize grpc-gateway event-stream framing
		if strings.HasPrefix(trimmed, "event: ") {
			// skip event labels
			continue
		}
		if strings.HasPrefix(trimmed, "data: ") {
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "data: "))
		}
		// Drop any non-JSON stray lines to avoid leaking logs into SSE
		if !isLikelyJSON([]byte(trimmed)) {
			continue
		}

		// Ensure headers are written once before body
		if !s.wroteHeader {
			s.WriteHeader(http.StatusOK)
		}

		payload := s.reframeChunk(trimmed)
		if _, e := s.ResponseWriter.Write([]byte("data: ")); e != nil {
			return 0, e
		}
		if _, e := s.ResponseWriter.Write(payload); e != nil {
			return 0, e
		}
		if _, e := s.ResponseWriter.Write([]byte("\n\n")); e != nil {
			return 0, e
		}
		if f, ok := s.ResponseWriter.(http.Flusher); ok {
			f.Flush()
		}
	}
	// keep only the unconsumed tail in buffer
	s.buf = s.buf[consumed:]
	return len(p), nil
}

func (s *sseWriter) reframeChunk(line string) []byte {
	if s.format == "openai" {
		return s.transformToOpenAIChunk(line)
	}
	// Default: pass-through JSON, but wrapped as SSE by Write()
	return []byte(line)
}

func (s *sseWriter) transformToOpenAIChunk(line string) []byte {
	// Try to parse JSON; if it fails, pass through
	var top map[string]interface{}
	if err := json.Unmarshal([]byte(line), &top); err != nil {
		return []byte(line)
	}
	// grpc-gateway uses {"result": {...}}, extract if present
	obj, ok := top["result"].(map[string]interface{})
	if !ok {
		obj = top
	}
	// Attempt to extract delta text from our response shape
	// Expected shape: choices[0].message.content[0].text
	text := ""
	if choices, ok := obj["choices"].([]interface{}); ok && len(choices) > 0 {
		if ch, ok := choices[0].(map[string]interface{}); ok {
			if msg, ok := ch["message"].(map[string]interface{}); ok {
				if content, ok := msg["content"].([]interface{}); ok && len(content) > 0 {
					if part, ok := content[0].(map[string]interface{}); ok {
						if t, ok := part["text"].(string); ok {
							text = t
						}
					}
				}
			}
			// Alternatively, if already delta-like
			if delta, ok := ch["delta"].(map[string]interface{}); ok {
				if c, ok := delta["content"].(string); ok {
					text = c
				}
			}
		}
	}
	// Build OpenAI-style chunk
	chunk := map[string]interface{}{
		"id":     obj["id"],
		"object": "chat.completion.chunk",
		"choices": []map[string]interface{}{
			{"delta": map[string]interface{}{"content": text}},
		},
	}
	b, err := json.Marshal(chunk)
	if err != nil {
		return []byte(line)
	}
	return b
}

func (s *sseWriter) flushPending() {
	// Emit [DONE] to signal end of stream
	if !s.wroteHeader {
		s.WriteHeader(http.StatusOK)
	}
	_, _ = s.ResponseWriter.Write([]byte("data: [DONE]\n\n"))
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	s.buf = s.buf[:0]
}
