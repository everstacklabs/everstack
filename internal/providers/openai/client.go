package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	clientx "github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
)

// Provider implements gw.Provider for OpenAI models.
type Provider struct {
	cfg    Config
	client *http.Client
}

func NewProvider(cfg Config) *Provider {
	cli := cfg.HTTPClient
	if cli == nil {
		cli = clientx.Default()
	}

	// Wrap the HTTP client with instrumented transport for automatic tracing
	if cli.Transport == nil {
		cli.Transport = http.DefaultTransport
	}
	cli.Transport = attrs.NewInstrumentedTransport(cli.Transport, "openai")

	// BaseURL should be provided by bootstrap via provider catalog; do not hardcode here.
	return &Provider{cfg: cfg, client: cli}
}

func (p *Provider) Name() string { return "openai" }

func (p *Provider) SupportsModel(model string) bool {
	if len(p.cfg.SupportedModels) == 0 {
		return strings.HasPrefix(model, "gpt-") || strings.HasPrefix(model, "text-embedding-")
	}
	model = strings.ToLower(model)
	for _, m := range p.cfg.SupportedModels {
		if strings.ToLower(m) == model {
			return true
		}
	}
	return false
}

// OpenAI Chat API payloads
type oaChatMessage struct {
	Role       string          `json:"role"`
	Content    []oaContentPart `json:"content,omitempty"`
	ToolCalls  []oaToolCall    `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type oaContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL any    `json:"image_url,omitempty"`
}

type oaToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function oaToolCallFunction `json:"function"`
}

type oaToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type oaTool struct {
	Type     string        `json:"type"`
	Function oaToolFuncDef `json:"function"`
}

type oaToolFuncDef struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
}

type oaChatRequest struct {
	Model               string                 `json:"model"`
	Messages            []oaChatMessage        `json:"messages"`
	Tools               []oaTool               `json:"tools,omitempty"`
	ToolChoice          interface{}            `json:"tool_choice,omitempty"`
	Temperature         float64                `json:"temperature,omitempty"`
	TopP                float64                `json:"top_p,omitempty"`
	MaxTokens           int                    `json:"max_tokens,omitempty"`
	MaxCompletionTokens int                    `json:"max_completion_tokens,omitempty"`
	Stop                []string               `json:"stop,omitempty"`
	Stream              bool                   `json:"stream,omitempty"`
	StreamOptions       *oaStreamOptions       `json:"stream_options,omitempty"`
	Store               bool                   `json:"store,omitempty"`
	Metadata            map[string]interface{} `json:"metadata,omitempty"`
}

type oaStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// oaStreamToolCall represents a tool call delta in a streaming response.
// Unlike oaToolCall, it includes an Index field used by OpenAI to correlate
// argument-continuation chunks with their originating tool call.
type oaStreamToolCall struct {
	Index    int                `json:"index"`
	ID       string             `json:"id,omitempty"`
	Type     string             `json:"type,omitempty"`
	Function oaToolCallFunction `json:"function"`
}

type oaChatChoice struct {
	Index   int `json:"index"`
	Message struct {
		Role      string         `json:"role"`
		Content   interface{}    `json:"content"` // string or []parts or null
		ToolCalls []oaToolCall   `json:"tool_calls,omitempty"`
	} `json:"message"`
	FinishReason string `json:"finish_reason"`
}

// oaTokenDetails represents OpenAI's detailed token breakdown
type oaTokenDetails struct {
	CachedTokens    int `json:"cached_tokens,omitempty"`
	ReasoningTokens int `json:"reasoning_tokens,omitempty"`
	AudioTokens     int `json:"audio_tokens,omitempty"`
	TextTokens      int `json:"text_tokens,omitempty"`
}

type oaChatResponse struct {
	ID      string         `json:"id"`
	Created int64          `json:"created"`
	Model   string         `json:"model"`
	Choices []oaChatChoice `json:"choices"`
	Usage   struct {
		PromptTokens            int             `json:"prompt_tokens"`
		CompletionTokens        int             `json:"completion_tokens"`
		TotalTokens             int             `json:"total_tokens"`
		PromptTokensDetails     *oaTokenDetails `json:"prompt_tokens_details,omitempty"`
		CompletionTokensDetails *oaTokenDetails `json:"completion_tokens_details,omitempty"`
	} `json:"usage"`
}

func toOAChatRequest(req gw.ChatCompletionRequest) oaChatRequest {
	msgs := make([]oaChatMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		msg := oaChatMessage{Role: string(m.Role)}

		// Convert content parts
		if len(m.Content) > 0 {
			parts := make([]oaContentPart, 0, len(m.Content))
			for _, c := range m.Content {
				switch c.Type {
				case "text":
					if c.Text != nil {
						parts = append(parts, oaContentPart{Type: "text", Text: *c.Text})
					}
				case "image_url":
					if c.ImageURL != nil {
						parts = append(parts, oaContentPart{Type: "image_url", ImageURL: map[string]string{"url": *c.ImageURL}})
					}
				}
			}
			msg.Content = parts
		}

		// Convert tool calls (from assistant messages)
		for _, tc := range m.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, oaToolCall{
				ID:   tc.ID,
				Type: tc.Type,
				Function: oaToolCallFunction{
					Name:      tc.Function.Name,
					Arguments: tc.Function.Arguments,
				},
			})
		}

		// Convert tool_call_id (for tool response messages)
		if m.ToolCallID != "" {
			msg.ToolCallID = m.ToolCallID
		}

		msgs = append(msgs, msg)
	}

	// Set store=true if metadata is provided (required by OpenAI API)
	store := len(req.Metadata) > 0

	// Determine whether to use max_tokens or max_completion_tokens
	maxTokens := req.Sampling.MaxTokens
	maxCompletionTokens := req.Sampling.MaxCompletionTokens

	// Models that require max_completion_tokens instead of max_tokens
	// o1 models, o3-mini models, and gpt-5 models
	requiresMaxCompletionTokens := strings.HasPrefix(req.Model, "o1") ||
		strings.HasPrefix(req.Model, "o3-mini") ||
		strings.HasPrefix(req.Model, "gpt-5")

	if requiresMaxCompletionTokens {
		// If max_completion_tokens is not set but max_tokens is, use max_tokens as max_completion_tokens
		if maxCompletionTokens == 0 && maxTokens > 0 {
			maxCompletionTokens = maxTokens
		}
		// Ensure max_tokens is not sent for these models
		maxTokens = 0
	}

	oaReq := oaChatRequest{
		Model:               req.Model,
		Messages:            msgs,
		Temperature:         req.Sampling.Temperature,
		TopP:                req.Sampling.TopP,
		MaxTokens:           maxTokens,
		MaxCompletionTokens: maxCompletionTokens,
		Stop:                req.Sampling.Stop,
		Stream:              req.Stream,
		Store:               store,
		Metadata:            req.Metadata,
	}

	// Convert tools
	for _, t := range req.Tools {
		oaReq.Tools = append(oaReq.Tools, oaTool{
			Type: t.Type,
			Function: oaToolFuncDef{
				Name:        t.Function.Name,
				Description: t.Function.Description,
				Parameters:  t.Function.Parameters,
			},
		})
	}

	// Convert tool_choice
	if req.ToolChoice != nil {
		oaReq.ToolChoice = req.ToolChoice
	}

	return oaReq
}

func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	if strings.TrimSpace(p.cfg.APIKey) == "" {
		return gw.ChatCompletionResponse{}, fmt.Errorf("openai api key not provided")
	}
	if req.Stream {
		return gw.ChatCompletionResponse{}, gw.ErrNotImplemented("chat_stream_unary")
	}
	payload := toOAChatRequest(req)
	buf, _ := json.Marshal(payload)

	// Apply a per-request timeout for the unary call to avoid long hangs
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.BaseURL+"/chat/completions", bytes.NewReader(buf))
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	p.setHeaders(httpReq.Header)

	// Observability: log outgoing provider request
	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "openai",
		"endpoint", p.cfg.BaseURL+"/chat/completions",
		"model", req.Model,
		"stream", false,
		"correlation_id", cid,
	).Info("provider request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	// Capture and monitor rate limit information
	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "openai", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, errors.New("openai chat error: " + string(b))
	}
	var oa oaChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&oa); err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	return p.toGatewayChatResponse(oa), nil
}

func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	if strings.TrimSpace(p.cfg.APIKey) == "" {
		return fmt.Errorf("openai api key not provided")
	}
	payload := toOAChatRequest(req)
	payload.Stream = true
	payload.StreamOptions = &oaStreamOptions{IncludeUsage: true}
	buf, _ := json.Marshal(payload)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.BaseURL+"/chat/completions", bytes.NewReader(buf))
	if err != nil {
		return err
	}
	p.setHeaders(httpReq.Header)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// Capture and monitor rate limit information for streaming
	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "openai", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return errors.New("openai chat stream error: " + string(b))
	}
	// OpenAI streams SSE events prefixed by "data: ", ending with [DONE].
	// Use bufio.Reader (same as Anthropic/Cohere) for correct buffering across reads.
	reader := bufio.NewReader(resp.Body)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			s := strings.TrimSpace(line)
			if s == "" || strings.HasPrefix(s, "event:") {
				// Empty line (event separator) or event label — skip.
				if err != nil {
					break
				}
				continue
			}
			if !strings.HasPrefix(s, "data:") {
				if err != nil {
					break
				}
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(s, "data:"))
			if data == "[DONE]" {
				return nil
			}

			var partial struct {
				ID      string `json:"id"`
				Created int64  `json:"created"`
				Model   string `json:"model"`
				Choices []struct {
					Index int `json:"index"`
					Delta struct {
						Content   interface{}       `json:"content"`
						ToolCalls []oaStreamToolCall `json:"tool_calls,omitempty"`
					} `json:"delta"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
				Usage *struct {
					PromptTokens            int             `json:"prompt_tokens"`
					CompletionTokens        int             `json:"completion_tokens"`
					TotalTokens             int             `json:"total_tokens"`
					PromptTokensDetails     *oaTokenDetails `json:"prompt_tokens_details,omitempty"`
					CompletionTokensDetails *oaTokenDetails `json:"completion_tokens_details,omitempty"`
				} `json:"usage,omitempty"`
			}
			if jsonErr := json.Unmarshal([]byte(data), &partial); jsonErr != nil {
				// Skip malformed chunks (matches Anthropic/Cohere behavior).
				if err != nil {
					break
				}
				continue
			}
			chunk := gw.ChatResponseChunk{ID: partial.ID, Created: time.Unix(partial.Created, 0).UTC(), Model: partial.Model}

			// Extract usage if present (typically in final chunk)
			if partial.Usage != nil {
				chunk.Usage = &gw.Usage{
					PromptTokens:     partial.Usage.PromptTokens,
					CompletionTokens: partial.Usage.CompletionTokens,
					TotalTokens:      partial.Usage.TotalTokens,
				}
				if partial.Usage.PromptTokensDetails != nil {
					chunk.Usage.PromptDetails = &gw.TokenDetails{
						CachedTokens:    partial.Usage.PromptTokensDetails.CachedTokens,
						ReasoningTokens: partial.Usage.PromptTokensDetails.ReasoningTokens,
						AudioTokens:     partial.Usage.PromptTokensDetails.AudioTokens,
						TextTokens:      partial.Usage.PromptTokensDetails.TextTokens,
					}
				}
				if partial.Usage.CompletionTokensDetails != nil {
					chunk.Usage.CompletionDetails = &gw.TokenDetails{
						CachedTokens:    partial.Usage.CompletionTokensDetails.CachedTokens,
						ReasoningTokens: partial.Usage.CompletionTokensDetails.ReasoningTokens,
						AudioTokens:     partial.Usage.CompletionTokensDetails.AudioTokens,
						TextTokens:      partial.Usage.CompletionTokensDetails.TextTokens,
					}
				}
			}

			for _, ch := range partial.Choices {
				var parts []gw.ContentPart
				switch v := ch.Delta.Content.(type) {
				case string:
					if v != "" {
						parts = append(parts, gw.Text(v))
					}
				case []interface{}:
					for _, pv := range v {
						if pm, ok := pv.(map[string]interface{}); ok {
							if t, ok := pm["type"].(string); ok && t == "text" {
								if txt, ok := pm["text"].(string); ok {
									parts = append(parts, gw.Text(txt))
								}
							}
						}
					}
				}
				// Convert streaming tool call deltas to gateway ToolCall
				var toolCalls []gw.ToolCall
				for _, tc := range ch.Delta.ToolCalls {
					toolCalls = append(toolCalls, gw.ToolCall{
						ID:   tc.ID,
						Type: tc.Type,
						Function: gw.ToolCallFunction{
							Name:      tc.Function.Name,
							Arguments: tc.Function.Arguments,
						},
					})
				}
				chunk.Choices = append(chunk.Choices, gw.ChoiceDelta{
					Index: ch.Index,
					Delta: gw.Message{
						Role:      gw.RoleAssistant,
						Content:   parts,
						ToolCalls: toolCalls,
					},
					FinishReason: ch.FinishReason,
				})
			}
			if err := onChunk(chunk); err != nil {
				return err
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
	return nil
}

func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	if strings.TrimSpace(p.cfg.APIKey) == "" {
		return gw.EmbeddingsResponse{}, fmt.Errorf("openai api key not provided")
	}
	payload := struct {
		Model string `json:"model"`
		Input string `json:"input"`
	}{Model: req.Model, Input: req.Input}
	buf, _ := json.Marshal(payload)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.BaseURL+"/embeddings", bytes.NewReader(buf))
	if err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	p.setHeaders(hreq.Header)
	resp, err := p.client.Do(hreq)
	if err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return gw.EmbeddingsResponse{}, errors.New("openai embeddings error: " + string(b))
	}
	var parsed struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	if len(parsed.Data) == 0 {
		return gw.EmbeddingsResponse{}, errors.New("no embedding returned")
	}
	return gw.EmbeddingsResponse{Embedding: parsed.Data[0].Embedding}, nil
}

func (p *Provider) setHeaders(h http.Header) {
	h.Set("Authorization", "Bearer "+p.cfg.APIKey)
	if p.cfg.Organization != "" {
		h.Set("OpenAI-Organization", p.cfg.Organization)
	}
	if p.cfg.Project != "" {
		h.Set("OpenAI-Project", p.cfg.Project)
	}
	h.Set("Content-Type", "application/json")
}

func (p *Provider) toGatewayChatResponse(oa oaChatResponse) gw.ChatCompletionResponse {
	choices := make([]gw.Choice, 0, len(oa.Choices))
	for _, c := range oa.Choices {
		var parts []gw.ContentPart
		switch v := c.Message.Content.(type) {
		case string:
			if v != "" {
				parts = append(parts, gw.Text(v))
			}
		case []interface{}:
			for _, pv := range v {
				if pm, ok := pv.(map[string]interface{}); ok && pm["type"] == "text" {
					if txt, ok := pm["text"].(string); ok {
						parts = append(parts, gw.Text(txt))
					}
				}
			}
		}

		// Convert tool calls from response
		var toolCalls []gw.ToolCall
		for _, tc := range c.Message.ToolCalls {
			toolCalls = append(toolCalls, gw.ToolCall{
				ID:   tc.ID,
				Type: tc.Type,
				Function: gw.ToolCallFunction{
					Name:      tc.Function.Name,
					Arguments: tc.Function.Arguments,
				},
			})
		}

		choices = append(choices, gw.Choice{
			Index:        c.Index,
			Message:      gw.Message{Role: gw.RoleAssistant, Content: parts, ToolCalls: toolCalls},
			FinishReason: c.FinishReason,
		})
	}

	usage := gw.Usage{
		PromptTokens:     oa.Usage.PromptTokens,
		CompletionTokens: oa.Usage.CompletionTokens,
		TotalTokens:      oa.Usage.TotalTokens,
	}

	// Parse detailed token breakdown if available
	if oa.Usage.PromptTokensDetails != nil {
		usage.PromptDetails = &gw.TokenDetails{
			CachedTokens:    oa.Usage.PromptTokensDetails.CachedTokens,
			ReasoningTokens: oa.Usage.PromptTokensDetails.ReasoningTokens,
			AudioTokens:     oa.Usage.PromptTokensDetails.AudioTokens,
			TextTokens:      oa.Usage.PromptTokensDetails.TextTokens,
		}
	}
	if oa.Usage.CompletionTokensDetails != nil {
		usage.CompletionDetails = &gw.TokenDetails{
			CachedTokens:    oa.Usage.CompletionTokensDetails.CachedTokens,
			ReasoningTokens: oa.Usage.CompletionTokensDetails.ReasoningTokens,
			AudioTokens:     oa.Usage.CompletionTokensDetails.AudioTokens,
			TextTokens:      oa.Usage.CompletionTokensDetails.TextTokens,
		}
	}

	return gw.ChatCompletionResponse{
		ID:      oa.ID,
		Created: time.Unix(oa.Created, 0).UTC(),
		Model:   oa.Model,
		Choices: choices,
		Usage:   usage,
	}
}

