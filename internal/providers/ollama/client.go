package ollama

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

	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	clientx "github.com/everstacklabs/everstack/internal/providers/httpclient"
)

// Provider implements the Ollama local LLM provider
type Provider struct {
	cfg    Config
	client *http.Client
}

// NewProvider creates a new Ollama provider
func NewProvider(cfg Config) *Provider {
	cli := clientx.Default()
	return &Provider{
		cfg:    cfg,
		client: cli,
	}
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "ollama"
}

// Wire types for Ollama API
type ollamaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ollamaChatReq struct {
	Model    string                 `json:"model"`
	Messages []ollamaMessage        `json:"messages"`
	Stream   bool                   `json:"stream"`
	Options  map[string]interface{} `json:"options,omitempty"`
}

type ollamaChatResp struct {
	Model     string `json:"model"`
	CreatedAt string `json:"created_at"`
	Message   struct {
		Content string `json:"content"`
	} `json:"message"`
	Done bool `json:"done"`
}

// Chat sends a chat completion request to Ollama
func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	messages := make([]ollamaMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		var textContent string
		for _, c := range m.Content {
			if c.Type == "text" && c.Text != nil {
				textContent = *c.Text
				break
			}
		}
		messages = append(messages, ollamaMessage{
			Role:    string(m.Role),
			Content: textContent,
		})
	}

	ollamaReq := ollamaChatReq{
		Model:    req.Model,
		Messages: messages,
		Stream:   false,
	}

	if req.Sampling.Temperature > 0 {
		ollamaReq.Options = map[string]interface{}{
			"temperature": req.Sampling.Temperature,
		}
	}

	body, _ := json.Marshal(ollamaReq)
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second) // Ollama can be slower
	defer cancel()

	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/api/chat", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")

	// Add authorization header for Ollama Cloud
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", fmt.Sprintf("Bearer %s", p.cfg.APIKey))
	}

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "ollama",
		"endpoint", p.cfg.BaseURL+"/api/chat",
		"model", req.Model,
		"stream", false,
		"correlation_id", cid,
	).Info("provider request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, fmt.Errorf("ollama error: %s", string(bodyBytes))
	}

	var ollamaResp ollamaChatResp
	if err := json.NewDecoder(resp.Body).Decode(&ollamaResp); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	choice := gw.Choice{
		Index:   0,
		Message: gw.NewMessage(gw.RoleAssistant, gw.Text(ollamaResp.Message.Content)),
	}

	usage := gw.Usage{
		PromptTokens:     0, // Ollama doesn't provide token counts in standard response
		CompletionTokens: 0,
		TotalTokens:      0,
	}

	return gw.NewChatResponse(fmt.Sprintf("ollama-%s", ollamaResp.CreatedAt), ollamaResp.Model, []gw.Choice{choice}, usage), nil
}

// ChatStream implements streaming for Ollama.
// Ollama uses NDJSON: each line is a complete JSON object when stream=true.
func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	messages := make([]ollamaMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		var textContent string
		for _, c := range m.Content {
			if c.Type == "text" && c.Text != nil {
				textContent = *c.Text
				break
			}
		}
		messages = append(messages, ollamaMessage{
			Role:    string(m.Role),
			Content: textContent,
		})
	}

	ollamaReq := ollamaChatReq{
		Model:    req.Model,
		Messages: messages,
		Stream:   true,
	}
	if req.Sampling.Temperature > 0 {
		ollamaReq.Options = map[string]interface{}{
			"temperature": req.Sampling.Temperature,
		}
	}

	body, _ := json.Marshal(ollamaReq)
	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/api/chat", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", fmt.Sprintf("Bearer %s", p.cfg.APIKey))
	}

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "ollama",
		"endpoint", p.cfg.BaseURL+"/api/chat",
		"model", req.Model,
		"stream", true,
		"correlation_id", cid,
	).Info("provider stream request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("ollama stream error: %s", string(bodyBytes))
	}

	// Ollama streams NDJSON: one JSON object per line.
	reader := bufio.NewReader(resp.Body)
	chunkID := fmt.Sprintf("ollama-%d", time.Now().Unix())

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			s := strings.TrimSpace(line)
			if s == "" {
				if err != nil {
					break
				}
				continue
			}

			var partial ollamaChatResp
			if jsonErr := json.Unmarshal([]byte(s), &partial); jsonErr != nil {
				if err != nil {
					break
				}
				continue
			}

			text := partial.Message.Content
			if text != "" {
				delta := gw.ChoiceDelta{
					Index: 0,
					Delta: gw.NewMessage(gw.RoleAssistant, gw.Text(text)),
				}
				chunk := gw.NewChatChunk(chunkID, partial.Model, []gw.ChoiceDelta{delta})
				if err := onChunk(chunk); err != nil {
					return err
				}
			}

			// Ollama signals end with "done": true
			if partial.Done {
				return nil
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

// Embed generates embeddings using Ollama
func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	ollamaReq := map[string]interface{}{
		"model":  req.Model,
		"prompt": req.Input,
	}

	body, _ := json.Marshal(ollamaReq)
	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/api/embeddings", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")

	// Add authorization header for Ollama Cloud
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", fmt.Sprintf("Bearer %s", p.cfg.APIKey))
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	defer resp.Body.Close()

	var ollamaResp struct {
		Embedding []float64 `json:"embedding"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&ollamaResp); err != nil {
		return gw.EmbeddingsResponse{}, err
	}

	return gw.EmbeddingsResponse{Embedding: ollamaResp.Embedding}, nil
}

// SupportsModel checks if a model is supported
func (p *Provider) SupportsModel(model string) bool {
	if len(p.cfg.SupportedModels) == 0 {
		return true // Ollama supports any locally available model
	}
	for _, m := range p.cfg.SupportedModels {
		if strings.EqualFold(m, model) {
			return true
		}
	}
	return false
}
