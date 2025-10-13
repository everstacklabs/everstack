package cohere

import (
	"bytes"
	"context"
	"encoding/json"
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
)

// Provider implements the Cohere LLM provider
type Provider struct {
	cfg    Config
	client *http.Client
}

// NewProvider creates a new Cohere provider
func NewProvider(cfg Config) *Provider {
	cli := clientx.Default()
	return &Provider{
		cfg:    cfg,
		client: cli,
	}
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "cohere"
}

// Wire types for Cohere API v2
type cohereMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type cohereChatReq struct {
	Model       string          `json:"model"`
	Messages    []cohereMessage `json:"messages"`
	Temperature float64         `json:"temperature,omitempty"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
}

type cohereChatResp struct {
	ID      string `json:"id"`
	Message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"message"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// Chat sends a chat completion request to Cohere
func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	// Transform gateway request to Cohere format
	messages := make([]cohereMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		var textContent string
		for _, c := range m.Content {
			if c.Type == "text" && c.Text != nil {
				textContent = *c.Text
				break
			}
		}
		messages = append(messages, cohereMessage{
			Role:    string(m.Role),
			Content: textContent,
		})
	}

	cohereReq := cohereChatReq{
		Model:    req.Model,
		Messages: messages,
	}

	if req.Sampling.Temperature > 0 {
		cohereReq.Temperature = req.Sampling.Temperature
	}
	if req.Sampling.MaxTokens > 0 {
		cohereReq.MaxTokens = req.Sampling.MaxTokens
	}

	body, _ := json.Marshal(cohereReq)
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/v2/chat", bytes.NewReader(body))
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "cohere",
		"endpoint", p.cfg.BaseURL+"/v2/chat",
		"model", req.Model,
		"stream", false,
		"correlation_id", cid,
	).Info("provider request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "cohere", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, fmt.Errorf("cohere error: %s", string(bodyBytes))
	}

	var cohereResp cohereChatResp
	if err := json.NewDecoder(resp.Body).Decode(&cohereResp); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	choice := gw.Choice{
		Index:   0,
		Message: gw.NewMessage(gw.RoleAssistant, gw.Text(cohereResp.Message.Content)),
	}

	usage := gw.Usage{
		PromptTokens:     cohereResp.Usage.InputTokens,
		CompletionTokens: cohereResp.Usage.OutputTokens,
		TotalTokens:      cohereResp.Usage.InputTokens + cohereResp.Usage.OutputTokens,
	}

	return gw.NewChatResponse(cohereResp.ID, req.Model, []gw.Choice{choice}, usage), nil
}

// ChatStream implements streaming (not supported for Cohere yet)
func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	return gw.ErrNotImplemented("cohere_chat_stream")
}

// Embed generates embeddings using Cohere
func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	cohereReq := map[string]interface{}{
		"texts":      []string{req.Input},
		"model":      req.Model,
		"input_type": "search_document",
	}

	body, _ := json.Marshal(cohereReq)
	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/v2/embed", bytes.NewReader(body))
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	defer resp.Body.Close()

	var cohereResp struct {
		Embeddings [][]float64 `json:"embeddings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cohereResp); err != nil {
		return gw.EmbeddingsResponse{}, err
	}

	if len(cohereResp.Embeddings) > 0 {
		return gw.EmbeddingsResponse{Embedding: cohereResp.Embeddings[0]}, nil
	}

	return gw.EmbeddingsResponse{Embedding: []float64{}}, nil
}

// SupportsModel checks if a model is supported
func (p *Provider) SupportsModel(model string) bool {
	if len(p.cfg.SupportedModels) == 0 {
		return true
	}
	for _, m := range p.cfg.SupportedModels {
		if strings.EqualFold(m, model) {
			return true
		}
	}
	return false
}
