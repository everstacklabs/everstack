package cohere

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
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
	Stream      bool            `json:"stream,omitempty"`
}

type cohereChatResp struct {
	ID      string `json:"id"`
	Message struct {
		Role    string      `json:"role"`
		Content interface{} `json:"content"` // Can be string or array
	} `json:"message"`
	Usage struct {
		Tokens struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"tokens"`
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

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "cohere", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		errorMsg := "cohere error: " + string(bodyBytes)
		return gw.ChatCompletionResponse{}, fmt.Errorf("%s", errorMsg)
	}

	var cohereResp cohereChatResp
	if err := json.NewDecoder(resp.Body).Decode(&cohereResp); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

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
		PromptTokens:     cohereResp.Usage.Tokens.InputTokens,
		CompletionTokens: cohereResp.Usage.Tokens.OutputTokens,
		TotalTokens:      cohereResp.Usage.Tokens.InputTokens + cohereResp.Usage.Tokens.OutputTokens,
	}

	return gw.NewChatResponse(cohereResp.ID, req.Model, []gw.Choice{choice}, usage), nil
}

// ChatStream implements streaming for Cohere
func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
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
		Stream:   true,
	}

	if req.Sampling.Temperature > 0 {
		cohereReq.Temperature = req.Sampling.Temperature
	}
	if req.Sampling.MaxTokens > 0 {
		cohereReq.MaxTokens = req.Sampling.MaxTokens
	}

	body, _ := json.Marshal(cohereReq)
	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/v2/chat", bytes.NewReader(body))
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// Monitor rate limits
	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "cohere", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		errorMsg := "cohere stream error: " + string(bodyBytes)
		return fmt.Errorf("%s", errorMsg)
	}

	// Parse SSE stream
	reader := bufio.NewReader(resp.Body)
	var responseID, responseModel string
	var inputTokens, outputTokens int

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				break
			}
			return err
		}

		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// SSE format: "data: {...}"
		if !strings.HasPrefix(line, "data:") {
			continue
		}

		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}

		var event map[string]interface{}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			continue
		}

		// Handle different event types
		eventType, _ := event["type"].(string)
		switch eventType {
		case "message-start":
			// Extract message ID from Cohere v2 API
			if id, ok := event["id"].(string); ok {
				responseID = id
			}
			// Extract role from delta if present
			if delta, ok := event["delta"].(map[string]interface{}); ok {
				if msg, ok := delta["message"].(map[string]interface{}); ok {
					if model, ok := msg["model"].(string); ok {
						responseModel = model
					}
				}
			}

		case "content-start":
			// Optional: track when content starts streaming
			// No action needed, just acknowledging the event

		case "content-delta":
			// Extract text delta from nested structure
			if delta, ok := event["delta"].(map[string]interface{}); ok {
				if msg, ok := delta["message"].(map[string]interface{}); ok {
					if content, ok := msg["content"].(map[string]interface{}); ok {
						if text, ok := content["text"].(string); ok && text != "" {
							delta := gw.ChoiceDelta{
								Index: 0,
								Delta: gw.NewMessage(gw.RoleAssistant, gw.Text(text)),
							}
							chunk := gw.NewChatChunk(responseID, firstNonEmpty(responseModel, req.Model), []gw.ChoiceDelta{delta})
							if err := onChunk(chunk); err != nil {
								return err
							}
						}
					}
				}
			}

		case "content-end":
			// Optional: track when content ends
			// No action needed, just acknowledging the event

		case "message-end":
			// Extract ID if not already set
			if id, ok := event["id"].(string); ok && responseID == "" {
				responseID = id
			}

			// Extract final usage information from delta
			if delta, ok := event["delta"].(map[string]interface{}); ok {
				if usage, ok := delta["usage"].(map[string]interface{}); ok {
					if tokens, ok := usage["tokens"].(map[string]interface{}); ok {
						if input, ok := tokens["input_tokens"].(float64); ok {
							inputTokens = int(input)
						}
						if output, ok := tokens["output_tokens"].(float64); ok {
							outputTokens = int(output)
						}
					}
				}
			}

			// Send final chunk with usage
			if inputTokens > 0 || outputTokens > 0 {
				usage := &gw.Usage{
					PromptTokens:     inputTokens,
					CompletionTokens: outputTokens,
					TotalTokens:      inputTokens + outputTokens,
				}
				finalChunk := gw.ChatResponseChunk{
					ID:    responseID,
					Model: firstNonEmpty(responseModel, req.Model),
					Usage: usage,
				}
				if err := onChunk(finalChunk); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

// firstNonEmpty returns the first non-empty string
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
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
