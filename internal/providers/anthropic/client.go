package anthropic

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

	// Create HTTP client with instrumented transport for automatic tracing
	cli := clientx.Default()
	if cli.Transport == nil {
		cli.Transport = http.DefaultTransport
	}
	cli.Transport = attrs.NewInstrumentedTransport(cli.Transport, "anthropic")

	return &Provider{baseURL: base, apiKey: cfg.APIKey, version: ver, client: cli, models: m}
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
	InputTokens            int `json:"input_tokens"`
	OutputTokens           int `json:"output_tokens"`
	CacheReadInputTokens   int `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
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
	// Apply a per-request timeout for the unary call
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.messagesURL(), bytes.NewReader(b))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", p.apiKey)
	httpReq.Header.Set("anthropic-version", p.version)

	// Observability: log outgoing provider request
	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "anthropic",
		"endpoint", p.messagesURL(),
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
	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "anthropic", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, fmt.Errorf("anthropic chat error: %s", string(body))
	}
	var out messagesResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	var text string
	if len(out.Content) > 0 {
		text = out.Content[0].Text
	}
	choice := gw.Choice{Index: 0, Message: gw.NewMessage(gw.RoleAssistant, gw.Text(text))}
	usage := gw.Usage{
		PromptTokens:     out.Usage.InputTokens,
		CompletionTokens: out.Usage.OutputTokens,
		TotalTokens:      out.Usage.InputTokens + out.Usage.OutputTokens,
	}

	// Parse Anthropic's cache token details if available
	cachedTokens := out.Usage.CacheReadInputTokens + out.Usage.CacheCreationInputTokens
	if cachedTokens > 0 {
		usage.PromptDetails = &gw.TokenDetails{
			CachedTokens: cachedTokens,
			TextTokens:   out.Usage.InputTokens - cachedTokens,
		}
	}

	return gw.NewChatResponse(out.ID, req.Model, []gw.Choice{choice}, usage), nil
}

func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	// Send streaming request to Anthropic and parse SSE events
	wire, err := p.toClaude(req)
	if err != nil {
		return err
	}
	wire.Stream = true
	b, _ := json.Marshal(wire)
	httpReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.messagesURL(), bytes.NewReader(b))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", p.apiKey)
	httpReq.Header.Set("anthropic-version", p.version)
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// Capture and monitor rate limit information for streaming
	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "anthropic", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("anthropic chat error: %s", string(body))
	}

	reader := bufio.NewReader(resp.Body)
	var id, model string
	var inputTokens, outputTokens int
	var cacheReadInputTokens, cacheCreationInputTokens int

	// Track initial input tokens from message_start
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			s := strings.TrimSpace(line)
			if s == "" { // event separator
				continue
			}
			if strings.HasPrefix(s, "event:") {
				// ignore label; data JSON has type
				continue
			}
			if !strings.HasPrefix(s, "data:") {
				// ignore anything else
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(s, "data:"))
			if payload == "[DONE]" { // safety
				return nil
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(payload), &m); err != nil {
				// ignore malformed chunks
				continue
			}
			typ, _ := m["type"].(string)
			switch typ {
			case "message_start":
				if msg, ok := m["message"].(map[string]any); ok {
					if v, ok := msg["id"].(string); ok {
						id = v
					}
					if v, ok := msg["model"].(string); ok {
						model = v
					}
					// Extract input tokens from message_start
					if usage, ok := msg["usage"].(map[string]any); ok {
						if v, ok := usage["input_tokens"].(float64); ok {
							inputTokens = int(v)
						}
						// Extract cache tokens from message_start
						if v, ok := usage["cache_read_input_tokens"].(float64); ok {
							cacheReadInputTokens = int(v)
						}
						if v, ok := usage["cache_creation_input_tokens"].(float64); ok {
							cacheCreationInputTokens = int(v)
						}
					}
				}
			case "content_block_delta":
				if delta, ok := m["delta"].(map[string]any); ok {
					if deltaType, _ := delta["type"].(string); deltaType == "text_delta" {
						if txt, ok := delta["text"].(string); ok && txt != "" {
							d := gw.ChoiceDelta{Index: 0, Delta: gw.NewMessage(gw.RoleAssistant, gw.Text(txt))}
							if err := onChunk(gw.NewChatChunk(id, firstNonEmpty(model, req.Model), []gw.ChoiceDelta{d})); err != nil {
								return err
							}
						}
					}
				}
			case "message_delta":
				// Extract usage from message_delta (includes output_tokens)
				if usageData, ok := m["usage"].(map[string]any); ok {
					if v, ok := usageData["output_tokens"].(float64); ok {
						outputTokens = int(v)
					}
				}

				// Send a final chunk with usage data if available
				if inputTokens > 0 || outputTokens > 0 {
					usage := &gw.Usage{
						PromptTokens:     inputTokens,
						CompletionTokens: outputTokens,
						TotalTokens:      inputTokens + outputTokens,
					}
					// Add cache token details if available
					cachedTokens := cacheReadInputTokens + cacheCreationInputTokens
					if cachedTokens > 0 {
						usage.PromptDetails = &gw.TokenDetails{
							CachedTokens: cachedTokens,
							TextTokens:   inputTokens - cachedTokens,
						}
					}
					finalChunk := gw.ChatResponseChunk{
						ID:      id,
						Created: time.Now(),
						Model:   firstNonEmpty(model, req.Model),
						Choices: []gw.ChoiceDelta{},
						Usage:   usage,
					}
					if err := onChunk(finalChunk); err != nil {
						return err
					}
				}
			case "message_stop":
				return nil
			case "error":
				if errObj, ok := m["error"].(map[string]any); ok {
					if msg, ok := errObj["message"].(string); ok {
						return fmt.Errorf("anthropic stream error: %s", msg)
					}
				}
				return fmt.Errorf("anthropic stream error")
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{Embedding: nil}, gw.ErrNotImplemented("embeddings")
}

// helper
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
