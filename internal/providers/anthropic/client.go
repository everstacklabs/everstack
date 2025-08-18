package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

type Provider struct {
	baseURL string
	apiKey  string
	version string
	client  *http.Client
	models  map[string]struct{}
}

func NewProvider(cfg Config) *Provider {
	spec := DefaultSpec()
	base := cfg.BaseURL
	if base == "" {
		base = spec.BaseURL
	}
	// Normalize base: trim "/" and any trailing "/v1"
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(strings.ToLower(base), "/v1") {
		base = strings.TrimSuffix(base, "/v1")
	}
	ver := cfg.Version
	if ver == "" {
		ver = spec.APIVersion
	}
	m := make(map[string]struct{})
	for _, v := range cfg.Models {
		m[strings.ToLower(v)] = struct{}{}
	}
	return &Provider{baseURL: base, apiKey: cfg.APIKey, version: ver, client: &http.Client{Timeout: 60 * time.Second}, models: m}
}

func (p *Provider) Name() string { return "anthropic" }

func (p *Provider) SupportsModel(model string) bool {
	_, ok := p.models[strings.ToLower(model)]
	return ok
}

// --- wire types ---

type msg struct {
	Role    string          `json:"role"`
	Content []claudeContent `json:"content"`
}

type claudeContent struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type messagesReq struct {
	Model       string  `json:"model"`
	Messages    []msg   `json:"messages"`
	Stream      bool    `json:"stream,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type usageBlock struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type messagesResp struct {
	ID      string         `json:"id"`
	Type    string         `json:"type"`
	Role    string         `json:"role"`
	Content []contentBlock `json:"content"`
	Usage   usageBlock     `json:"usage"`
}

func (p *Provider) messagesURL() string {
	b := strings.TrimRight(p.baseURL, "/")
	// Build /v1/messages appropriately
	return b + "/v1/messages"
}

func (p *Provider) toClaude(req gw.ChatCompletionRequest) (messagesReq, error) {
	if p.apiKey == "" {
		return messagesReq{}, errors.New("anthropic api key not provided")
	}
	out := messagesReq{Model: req.Model, Stream: req.Stream}
	if req.Sampling.MaxTokens > 0 {
		out.MaxTokens = req.Sampling.MaxTokens
	}
	if req.Sampling.Temperature > 0 {
		out.Temperature = req.Sampling.Temperature
	}
	for _, m := range req.Messages {
		role := string(m.Role)
		if role == "assistant" {
			role = "assistant"
		} else {
			role = "user"
		}
		var parts []claudeContent
		for _, c := range m.Content {
			if c.Type == "text" && c.Text != nil {
				parts = append(parts, claudeContent{Type: "text", Text: *c.Text})
			}
		}
		out.Messages = append(out.Messages, msg{Role: role, Content: parts})
	}
	return out, nil
}

func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	wire, err := p.toClaude(req)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	b, _ := json.Marshal(wire)
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.messagesURL(), bytes.NewReader(b))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", p.apiKey)
	httpReq.Header.Set("anthropic-version", p.version)
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, fmt.Errorf("anthropic chat error: %s", string(body))
	}
	var out messagesResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	// Map back
	var text string
	if len(out.Content) > 0 {
		text = out.Content[0].Text
	}
	choice := gw.Choice{Index: 0, Message: gw.NewMessage(gw.RoleAssistant, gw.Text(text))}
	usage := gw.Usage{PromptTokens: out.Usage.InputTokens, CompletionTokens: out.Usage.OutputTokens, TotalTokens: out.Usage.InputTokens + out.Usage.OutputTokens}
	return gw.NewChatResponse(out.ID, req.Model, []gw.Choice{choice}, usage), nil
}

func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	// For brevity, use non-streaming endpoint and emit a single chunk; extend with Anthropic events if needed.
	resp, err := p.Chat(ctx, req)
	if err != nil {
		return err
	}
	delta := gw.ChoiceDelta{Index: 0, Delta: resp.Choices[0].Message}
	return onChunk(gw.NewChatChunk(resp.ID, resp.Model, []gw.ChoiceDelta{delta}))
}

func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{Embedding: nil}, gw.ErrNotImplemented("embeddings")
}
