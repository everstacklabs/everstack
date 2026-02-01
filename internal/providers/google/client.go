package google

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
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
)

// Provider implements the Google (Gemini) LLM provider
type Provider struct {
	cfg    Config
	client *http.Client
}

// NewProvider creates a new Google provider
func NewProvider(cfg Config) *Provider {
	cli := clientx.Default()
	return &Provider{
		cfg:    cfg,
		client: cli,
	}
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "gemini"
}

// Wire types for Google Gemini API
type geminiContent struct {
	Role  string                   `json:"role"`
	Parts []map[string]interface{} `json:"parts"`
}

type geminiChatReq struct {
	Contents         []geminiContent        `json:"contents"`
	GenerationConfig map[string]interface{} `json:"generationConfig,omitempty"`
}

type geminiChatResp struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount          int `json:"promptTokenCount"`
		CandidatesTokenCount      int `json:"candidatesTokenCount"`
		TotalTokenCount           int `json:"totalTokenCount"`
		CachedContentTokenCount   int `json:"cachedContentTokenCount,omitempty"`
		ThoughtTokenCount         int `json:"thoughtTokenCount,omitempty"` // For reasoning models like Gemini 2.0 Flash Thinking
	} `json:"usageMetadata"`
}

// Chat sends a chat completion request to Google Gemini
func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	contents := make([]geminiContent, 0, len(req.Messages))
	for _, msg := range req.Messages {
		var textContent string
		for _, c := range msg.Content {
			if c.Type == "text" && c.Text != nil {
				textContent = *c.Text
				break
			}
		}
		contents = append(contents, geminiContent{
			Role:  convertRole(string(msg.Role)),
			Parts: []map[string]interface{}{{"text": textContent}},
		})
	}

	genConfig := make(map[string]interface{})
	if req.Sampling.Temperature > 0 {
		genConfig["temperature"] = req.Sampling.Temperature
	}
	if req.Sampling.MaxTokens > 0 {
		genConfig["maxOutputTokens"] = req.Sampling.MaxTokens
	}

	geminiReq := geminiChatReq{
		Contents:         contents,
		GenerationConfig: genConfig,
	}

	body, _ := json.Marshal(geminiReq)
	url := fmt.Sprintf("%s/models/%s:generateContent", p.cfg.BaseURL, req.Model)

	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	httpReq, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	httpReq.Header.Set("x-goog-api-key", p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "google",
		"endpoint", url,
		"model", req.Model,
		"stream", false,
		"correlation_id", cid,
	).Info("provider request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "google", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, fmt.Errorf("google error: %s", string(bodyBytes))
	}

	var geminiResp geminiChatResp
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	var content string
	if len(geminiResp.Candidates) > 0 && len(geminiResp.Candidates[0].Content.Parts) > 0 {
		content = geminiResp.Candidates[0].Content.Parts[0].Text
	}

	choice := gw.Choice{
		Index:   0,
		Message: gw.NewMessage(gw.RoleAssistant, gw.Text(content)),
	}

	usage := gw.Usage{
		PromptTokens:     geminiResp.UsageMetadata.PromptTokenCount,
		CompletionTokens: geminiResp.UsageMetadata.CandidatesTokenCount,
		TotalTokens:      geminiResp.UsageMetadata.TotalTokenCount,
	}

	// Parse Gemini-specific token details if available
	if geminiResp.UsageMetadata.CachedContentTokenCount > 0 {
		usage.PromptDetails = &gw.TokenDetails{
			CachedTokens: geminiResp.UsageMetadata.CachedContentTokenCount,
			TextTokens:   geminiResp.UsageMetadata.PromptTokenCount - geminiResp.UsageMetadata.CachedContentTokenCount,
		}
	}
	// Track reasoning/thought tokens for Gemini 2.0 Flash Thinking models
	if geminiResp.UsageMetadata.ThoughtTokenCount > 0 {
		if usage.CompletionDetails == nil {
			usage.CompletionDetails = &gw.TokenDetails{}
		}
		usage.CompletionDetails.ReasoningTokens = geminiResp.UsageMetadata.ThoughtTokenCount
		usage.CompletionDetails.TextTokens = geminiResp.UsageMetadata.CandidatesTokenCount - geminiResp.UsageMetadata.ThoughtTokenCount
	}

	return gw.NewChatResponse(fmt.Sprintf("google-%d", time.Now().Unix()), req.Model, []gw.Choice{choice}, usage), nil
}

// ChatStream implements streaming for Google Gemini.
// Gemini's streamGenerateContent returns newline-delimited JSON objects,
// each with the same structure as the non-streaming response but with partial content.
func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	contents := make([]geminiContent, 0, len(req.Messages))
	for _, msg := range req.Messages {
		var textContent string
		for _, c := range msg.Content {
			if c.Type == "text" && c.Text != nil {
				textContent = *c.Text
				break
			}
		}
		contents = append(contents, geminiContent{
			Role:  convertRole(string(msg.Role)),
			Parts: []map[string]interface{}{{"text": textContent}},
		})
	}

	genConfig := make(map[string]interface{})
	if req.Sampling.Temperature > 0 {
		genConfig["temperature"] = req.Sampling.Temperature
	}
	if req.Sampling.MaxTokens > 0 {
		genConfig["maxOutputTokens"] = req.Sampling.MaxTokens
	}

	geminiReq := geminiChatReq{
		Contents:         contents,
		GenerationConfig: genConfig,
	}

	body, _ := json.Marshal(geminiReq)
	url := fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", p.cfg.BaseURL, req.Model)

	httpReq, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	httpReq.Header.Set("x-goog-api-key", p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "google",
		"endpoint", url,
		"model", req.Model,
		"stream", true,
		"correlation_id", cid,
	).Info("provider stream request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "google", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("google stream error: %s", string(bodyBytes))
	}

	// Gemini with alt=sse returns SSE-formatted events with "data:" prefix.
	reader := bufio.NewReader(resp.Body)
	chunkID := fmt.Sprintf("google-%d", time.Now().Unix())

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			s := strings.TrimSpace(line)
			if s == "" || !strings.HasPrefix(s, "data:") {
				if err != nil {
					break
				}
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(s, "data:"))

			var partial geminiChatResp
			if jsonErr := json.Unmarshal([]byte(data), &partial); jsonErr != nil {
				if err != nil {
					break
				}
				continue
			}

			// Extract text from candidates
			var text string
			if len(partial.Candidates) > 0 && len(partial.Candidates[0].Content.Parts) > 0 {
				text = partial.Candidates[0].Content.Parts[0].Text
			}
			if text == "" {
				if err != nil {
					break
				}
				continue
			}

			delta := gw.ChoiceDelta{
				Index: 0,
				Delta: gw.NewMessage(gw.RoleAssistant, gw.Text(text)),
			}
			chunk := gw.NewChatChunk(chunkID, req.Model, []gw.ChoiceDelta{delta})

			// Add usage from final chunk if available
			if partial.UsageMetadata.TotalTokenCount > 0 {
				chunk.Usage = &gw.Usage{
					PromptTokens:     partial.UsageMetadata.PromptTokenCount,
					CompletionTokens: partial.UsageMetadata.CandidatesTokenCount,
					TotalTokens:      partial.UsageMetadata.TotalTokenCount,
				}
				if partial.UsageMetadata.CachedContentTokenCount > 0 {
					chunk.Usage.PromptDetails = &gw.TokenDetails{
						CachedTokens: partial.UsageMetadata.CachedContentTokenCount,
					}
				}
				if partial.UsageMetadata.ThoughtTokenCount > 0 {
					chunk.Usage.CompletionDetails = &gw.TokenDetails{
						ReasoningTokens: partial.UsageMetadata.ThoughtTokenCount,
					}
				}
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

// Embed generates embeddings using Google
func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	geminiReq := map[string]interface{}{
		"content": map[string]interface{}{
			"parts": []map[string]interface{}{{"text": req.Input}},
		},
	}

	body, _ := json.Marshal(geminiReq)
	url := fmt.Sprintf("%s/models/%s:embedContent", p.cfg.BaseURL, req.Model)
	httpReq, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	httpReq.Header.Set("x-goog-api-key", p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	defer resp.Body.Close()

	var geminiResp struct {
		Embedding struct {
			Values []float64 `json:"values"`
		} `json:"embedding"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return gw.EmbeddingsResponse{}, err
	}

	return gw.EmbeddingsResponse{Embedding: geminiResp.Embedding.Values}, nil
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

// convertRole converts OpenAI-style roles to Gemini roles
func convertRole(role string) string {
	switch role {
	case "system", "user":
		return "user"
	case "assistant":
		return "model"
	default:
		return "user"
	}
}
