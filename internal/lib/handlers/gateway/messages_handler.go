package gateway

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// MessagesHandler mirrors the TS messagesHandler: parses request JSON and headers,
// constructs per-request overrides, routes via router, and supports SSE when stream=true.
func MessagesHandler(router *Router, defaultModel string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// Parse JSON body into a generic map shaped like ChatCompletionRequest
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}

		// Build normalized request
		req, err := buildChatRequestFromBody(ctx, body, r.Header, defaultModel)
		if err != nil {
			// RouterError -> 400, else 500
			if _, ok := err.(RouterError); ok {
				writeJSONError(w, http.StatusBadRequest, err.Error())
			} else {
				writeJSONError(w, http.StatusInternalServerError, "Something went wrong")
			}
			return
		}

		// Streaming path via SSE if requested
		if req.Stream {
			sender := NewSSEStreamSender(w)
			if err := HandleChatStream(ctx, router, req, func(c ChatResponseChunk) error { return sender.Send(&c) }); err != nil {
				writeJSONError(w, http.StatusInternalServerError, err.Error())
			}
			return
		}

		// Unary path
		resp, err := HandleChat(ctx, router, req)
		if err != nil {
			if _, ok := err.(RouterError); ok {
				writeJSONError(w, http.StatusBadRequest, err.Error())
			} else {
				writeJSONError(w, http.StatusInternalServerError, "Something went wrong")
			}
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
}

func buildChatRequestFromBody(ctx context.Context, body map[string]interface{}, hdr http.Header, defaultModel string) (ChatCompletionRequest, error) {
	// Extract model if present; else from header override; else default
	headers := make(map[string]string)
	for k, vv := range hdr {
		if len(vv) > 0 {
			headers[k] = vv[0]
		}
	}
	overrides := ConstructConfigFromHeaders(headers)

	// Build messages array
	var messages []Message
	if rawMsgs, ok := body["messages"].([]interface{}); ok {
		for _, rm := range rawMsgs {
			if m, ok := rm.(map[string]interface{}); ok {
				role := RoleUser
				if rv, ok := m["role"].(string); ok && rv != "" {
					role = MessageRole(rv)
				}
				var parts []ContentPart
				if rawParts, ok := m["content"].([]interface{}); ok {
					for _, rp := range rawParts {
						if p, ok := rp.(map[string]interface{}); ok {
							if t, ok := p["type"].(string); ok {
								switch t {
								case "text":
									if txt, ok := p["text"].(string); ok {
										parts = append(parts, Text(txt))
									}
								case "image_url":
									if u, ok := p["image_url"].(string); ok {
										parts = append(parts, ImageURL(u))
									}
								}
							}
						}
					}
				}
				messages = append(messages, NewMessage(role, parts...))
			}
		}
	}

	model := defaultModel
	if mv, ok := body["model"].(string); ok && mv != "" {
		model = mv
	}
	if ov, ok := overrides["model"]; ok && ov != "" {
		model = ov
	}
	if model == "" {
		return ChatCompletionRequest{}, RouterError{Message: "no model specified"}
	}

	stream := false
	if sv, ok := body["stream"].(bool); ok {
		stream = sv
	} else {
		if feat, _ := ctx.Value(contextkeys.FeaturesConfig).(*validator.FeaturesConfig); feat != nil && feat.Gateway.EnableStreaming {
			stream = true
		}
	}

	// Sampling overrides from body
	sampling := SamplingParams{}
	if sam, ok := body["sampling"].(map[string]interface{}); ok {
		if v, ok := sam["temperature"].(float64); ok {
			sampling.Temperature = v
		}
		if v, ok := sam["top_p"].(float64); ok {
			sampling.TopP = v
		}
		if v, ok := sam["max_tokens"].(float64); ok {
			sampling.MaxTokens = int(v)
		}
	}
	if tv, ok := overrides["temperature"]; ok {
		if f, err := parseFloat(tv); err == nil {
			sampling.Temperature = f
		}
	}

	return ChatCompletionRequest{Model: model, Messages: messages, Sampling: sampling, Stream: stream}, nil
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"status": "failure", "message": msg})
}

func parseFloat(s string) (float64, error) {
	var f float64
	err := json.Unmarshal([]byte(s), &f)
	if err == nil {
		return f, nil
	}
	return 0, err
}
