// Package geminiwire holds the request and response conversions that the
// Gemini API (google) and Vertex AI (vertex_ai) adapters share. Both speak
// the generateContent wire format.
//
// References:
//   - https://ai.google.dev/api/generate-content
//   - https://ai.google.dev/api/caching (Content, Part, FunctionResponse, ToolConfig)
//   - https://cloud.google.com/vertex-ai/generative-ai/docs/model-reference/inference
package geminiwire

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"

	"connectrpc.com/connect"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// Blob is Part.inlineData: base64 bytes with their MIME type.
type Blob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

// FileData is Part.fileData: a URI the upstream fetches itself.
type FileData struct {
	MimeType string `json:"mimeType,omitempty"`
	FileURI  string `json:"fileUri"`
}

// InvalidRequest reports a request the adapter cannot translate. It is a
// Connect InvalidArgument error, so the gateway answers 400 instead of 500,
// and it is not an UpstreamError: no upstream was called.
func InvalidRequest(format string, args ...interface{}) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
}

// Dialect selects which image URIs fileData may carry.
type Dialect int

const (
	// GeminiAPI accepts public https URLs in fileData; mimeType is optional
	// (https://ai.google.dev/gemini-api/docs/file-input-methods).
	GeminiAPI Dialect = iota
	// Vertex accepts gs:// and public http(s) URIs in fileData; mimeType is
	// required (Vertex inference reference, FileData).
	Vertex
)

// Image converts an OpenAI-style image_url into inline data (data URLs) or
// file data (remote URIs the upstream fetches; the gateway never fetches).
// Exactly one of the returned pointers is non-nil when err is nil. Errors
// never echo the URL, which may be signed.
func Image(imageURL string, dialect Dialect) (*Blob, *FileData, error) {
	imageURL = strings.TrimSpace(imageURL)
	if strings.HasPrefix(imageURL, "data:") {
		header, data, ok := strings.Cut(strings.TrimPrefix(imageURL, "data:"), ",")
		media, encoded := strings.CutSuffix(header, ";base64")
		if !ok || !encoded || media == "" || data == "" {
			return nil, nil, InvalidRequest("image data URLs must be base64 encoded with a media type (data:<type>;base64,<data>)")
		}
		if _, err := base64.StdEncoding.DecodeString(data); err != nil {
			return nil, nil, InvalidRequest("image data URL is not valid base64")
		}
		return &Blob{MimeType: media, Data: data}, nil, nil
	}
	u, err := url.Parse(imageURL)
	if err != nil || u.Host == "" {
		return nil, nil, InvalidRequest("unsupported image URL: send a base64 data URL or a public https URL")
	}
	mime := imageMimeFromPath(u.Path)
	switch dialect {
	case Vertex:
		if u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "gs" {
			return nil, nil, InvalidRequest("unsupported image URL scheme %q: Vertex AI takes base64 data URLs, gs:// or public http(s) URLs", u.Scheme)
		}
		if mime == "" {
			return nil, nil, InvalidRequest("cannot tell the image type from the URL: Vertex AI needs a .png, .jpg, .jpeg, .gif or .webp URL, or a base64 data URL")
		}
	default:
		if u.Scheme != "https" {
			return nil, nil, InvalidRequest("unsupported image URL scheme %q: Gemini takes base64 data URLs or public https URLs", u.Scheme)
		}
	}
	return nil, &FileData{MimeType: mime, FileURI: imageURL}, nil
}

func imageMimeFromPath(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

// SystemText returns the text of a system message, for systemInstruction
// (which is text only). Non-text content is rejected rather than dropped.
func SystemText(m gw.Message) ([]string, error) {
	var out []string
	for _, c := range m.Content {
		if c.Type != "text" {
			return nil, InvalidRequest("system messages accept text only, got %q content", c.Type)
		}
		if c.Text != nil && *c.Text != "" {
			out = append(out, *c.Text)
		}
	}
	return out, nil
}

// ToolResultName returns the declared function name for the tool result at
// msgs[i]. FunctionResponse.name must be the function's name, and the
// gateway's tool call ids for Gemini are synthetic (call_0, call_1, ...)
// and repeat across turns, so the match is made against the nearest
// preceding assistant turn that made tool calls, never the whole history.
func ToolResultName(msgs []gw.Message, i int) (string, error) {
	id := msgs[i].ToolCallID
	for j := i - 1; j >= 0; j-- {
		if msgs[j].Role != gw.RoleAssistant || len(msgs[j].ToolCalls) == 0 {
			continue
		}
		for _, tc := range msgs[j].ToolCalls {
			if tc.ID == id && tc.Function.Name != "" {
				return tc.Function.Name, nil
			}
		}
		break
	}
	// The id is caller-chosen and not echoed: retrypolicy still matches
	// substrings such as "401" when classifying untyped errors.
	return "", InvalidRequest("a tool result's tool_call_id does not match any tool call in the preceding assistant message")
}

// ToolResultResponse decodes a tool result as the functionResponse.response
// object; non-object output is wrapped as {"result": ...}.
func ToolResultResponse(text string) map[string]interface{} {
	var resp map[string]interface{}
	if err := json.Unmarshal([]byte(text), &resp); err != nil || resp == nil {
		resp = map[string]interface{}{"result": text}
	}
	return resp
}

// ToolConfig maps OpenAI tool_choice to toolConfig.functionCallingConfig.
func ToolConfig(choice interface{}) map[string]interface{} {
	if choice == nil {
		return nil
	}
	config := map[string]interface{}{}
	switch c := choice.(type) {
	case string:
		switch c {
		case "auto":
			config["mode"] = "AUTO"
		case "none":
			config["mode"] = "NONE"
		case "required":
			config["mode"] = "ANY"
		default:
			return nil
		}
	case map[string]interface{}:
		f, ok := c["function"].(map[string]interface{})
		if !ok {
			return nil
		}
		config["mode"] = "ANY"
		config["allowedFunctionNames"] = []string{fmt.Sprint(f["name"])}
	default:
		return nil
	}
	return map[string]interface{}{"functionCallingConfig": config}
}

// FinishReason maps a Candidate.finishReason to a gateway finish reason.
// Vertex documents the values both bare and with a FINISH_REASON_ prefix,
// so both are accepted. Unknown values pass through lowercased.
func FinishReason(reason string) string {
	r := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(reason)), "FINISH_REASON_")
	switch r {
	case "":
		return ""
	case "STOP":
		return "stop"
	case "MAX_TOKENS":
		return "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII",
		"IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT", "IMAGE_RECITATION", "MODEL_ARMOR":
		return "content_filter"
	default:
		return strings.ToLower(r)
	}
}

// PromptFeedback is GenerateContentResponse.promptFeedback. A blocked prompt
// gets a blockReason and no candidates.
type PromptFeedback struct {
	BlockReason string `json:"blockReason,omitempty"`
}

// UpstreamError decodes a Google error body
// ({"error":{"code":..,"message":..,"status":..}}) into a typed upstream
// error carrying the HTTP status. The status string goes in Type.
func UpstreamError(provider string, statusCode int, body []byte) *gw.UpstreamError {
	e := gw.NewUpstreamError(provider, statusCode, body)
	if e.Type == "" {
		var envelope struct {
			Error struct {
				Status string `json:"status"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &envelope) == nil {
			e.Type = envelope.Error.Status
		}
	}
	return e
}

// ErrStreamTruncated wraps io.ErrUnexpectedEOF for a stream that ended
// without a finish reason.
func ErrStreamTruncated(provider string) error {
	return fmt.Errorf("%s stream ended without a finish reason: %w", provider, io.ErrUnexpectedEOF)
}
