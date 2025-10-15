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
		Role    string      `json:"role"`
		Content interface{} `json:"content"` // Can be string or array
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
		// Map gateway roles to Cohere roles
		var cohereRole string
		switch m.Role {
		case gw.RoleSystem:
			cohereRole = "system"
		case gw.RoleUser:
			cohereRole = "user"
		case gw.RoleAssistant:
			cohereRole = "assistant"
		case gw.RoleFunction, gw.RoleTool:
			cohereRole = "tool"
		default:
			cohereRole = "user"
		}

		messages = append(messages, cohereMessage{
			Role:    cohereRole,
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
		logger.WithFields(
			"provider", "cohere",
			"error", err.Error(),
			"correlation_id", cid,
		).Error("cohere request failed")
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "cohere", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		errorMsg := fmt.Sprintf("cohere error: %s", string(bodyBytes))
		logger.WithFields(
			"provider", "cohere",
			"status_code", resp.StatusCode,
			"error_body", string(bodyBytes),
			"correlation_id", cid,
		).Error("cohere API error")
		return gw.ChatCompletionResponse{}, fmt.Errorf(errorMsg)
	}

	var cohereResp cohereChatResp
	if err := json.NewDecoder(resp.Body).Decode(&cohereResp); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	// Debug: Log the raw response
	logger.WithFields(
		"provider", "cohere",
		"response_id", cohereResp.ID,
		"message_role", cohereResp.Message.Role,
		"content_type", fmt.Sprintf("%T", cohereResp.Message.Content),
		"content_value", cohereResp.Message.Content,
		"usage", cohereResp.Usage,
		"correlation_id", cid,
	).Info("cohere response debug")

	// Handle content that can be string or array or object
	var contentText string
	switch content := cohereResp.Message.Content.(type) {
	case string:
		contentText = content
	case []interface{}:
		// If content is an array, process each item
		var parts []string
		for _, item := range content {
			switch itemTyped := item.(type) {
			case string:
				parts = append(parts, itemTyped)
			case map[string]interface{}:
				if text, ok := itemTyped["text"].(string); ok {
					parts = append(parts, text)
				}
			default:
				parts = append(parts, fmt.Sprintf("%v", item))
			}
		}
		contentText = strings.Join(parts, "")
	case map[string]interface{}:
		// If content is an object, extract text field
		if text, ok := content["text"].(string); ok {
			contentText = text
		} else {
			contentText = fmt.Sprintf("%v", content)
		}
	default:
		contentText = fmt.Sprintf("%v", content)
	}

	choice := gw.Choice{
		Index:   0,
		Message: gw.NewMessage(gw.RoleAssistant, gw.Text(contentText)),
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
