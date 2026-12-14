package google

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	providerutil "github.com/everstacklabs/everstack/internal/providers"
	"github.com/everstacklabs/everstack/internal/providers/google/geminiusage"
	"github.com/everstacklabs/everstack/internal/providers/google/geminiwire"
	clientx "github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
)

// Provider implements the Google (Gemini) LLM provider
type Provider struct {
	cfg    Config
	client *http.Client

	// unaryClient serves non-streaming calls. It omits the shared transport's
	// ResponseHeaderTimeout, which would otherwise cap total generation time,
	// since a unary upstream withholds response headers until the completion
	// is finished.
	unaryClient *http.Client
}

// NewProvider creates a new Google provider
func NewProvider(cfg Config) *Provider {
	// The instrumented transport records the upstream status on the span,
	// which the public uptime needs: this adapter's errors carry only the
	// body.
	cli := clientx.Default()
	cli.Transport = attrs.NewInstrumentedTransport(cli.Transport, "gemini")
	unary := clientx.Unary()
	unary.Transport = attrs.NewInstrumentedTransport(unary.Transport, "gemini")
	return &Provider{
		cfg:         cfg,
		client:      cli,
		unaryClient: unary,
	}
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "gemini"
}

// --- Wire types for Google Gemini API ---

type geminiToolDecl struct {
	FunctionDeclarations []geminiFuncDecl `json:"functionDeclarations,omitempty"`
}

type geminiFuncDecl struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
}

type geminiChatReq struct {
	SystemInstruction *geminiwire.Content    `json:"systemInstruction,omitempty"`
	ToolConfig        map[string]interface{} `json:"toolConfig,omitempty"`
	Contents          []geminiwire.Content   `json:"contents"`
	Tools             []geminiToolDecl       `json:"tools,omitempty"`
	GenerationConfig  map[string]interface{} `json:"generationConfig,omitempty"`
}

type geminiChatResp struct {
	Candidates []struct {
		FinishReason string `json:"finishReason"`
		Content      struct {
			Parts []struct {
				Text             string                   `json:"text,omitempty"`
				ThoughtSignature string                   `json:"thoughtSignature,omitempty"`
				FunctionCall     *geminiwire.FunctionCall `json:"functionCall,omitempty"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	PromptFeedback geminiwire.PromptFeedback `json:"promptFeedback"`
	UsageMetadata  geminiusage.Metadata      `json:"usageMetadata"`
}

// finishReason is the gateway finish reason of a response or stream chunk,
// or "" when it carries none. A blocked prompt has no candidates and a
// promptFeedback.blockReason.
func (r geminiChatResp) finishReason() string {
	if len(r.Candidates) > 0 {
		return geminiwire.FinishReason(r.Candidates[0].FinishReason)
	}
	if r.PromptFeedback.BlockReason != "" {
		return "content_filter"
	}
	return ""
}

// --- Conversion helpers ---

func convertTools(tools []gw.ToolDefinition) []geminiToolDecl {
	if len(tools) == 0 {
		return nil
	}
	decls := make([]geminiFuncDecl, 0, len(tools))
	for _, t := range tools {
		decls = append(decls, geminiFuncDecl{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			Parameters:  t.Function.Parameters,
		})
	}
	return []geminiToolDecl{{FunctionDeclarations: decls}}
}

func buildRequestBody(req gw.ChatCompletionRequest) ([]byte, error) {
	genConfig := make(map[string]interface{})
	if req.Sampling.Temperature > 0 || req.Sampling.TemperatureConfigured {
		genConfig["temperature"] = req.Sampling.Temperature
	}
	if req.Sampling.MaxTokens > 0 {
		genConfig["maxOutputTokens"] = req.Sampling.MaxTokens
	} else if req.Sampling.MaxCompletionTokens > 0 {
		genConfig["maxOutputTokens"] = req.Sampling.MaxCompletionTokens
	}
	if len(req.Sampling.Stop) > 0 {
		genConfig["stopSequences"] = req.Sampling.Stop
	}
	applySamplingWindow(genConfig, req.Sampling)
	applyThinkingConfig(genConfig, req.Sampling)

	contents, system, err := geminiwire.Messages(req.Messages, geminiwire.GeminiAPI)
	if err != nil {
		return nil, err
	}
	geminiReq := geminiChatReq{
		SystemInstruction: system,
		Contents:          contents,
		ToolConfig:        geminiToolConfig(req.ToolChoice),
		Tools:             convertTools(req.Tools),
		GenerationConfig:  genConfig,
	}
	return json.Marshal(geminiReq)
}

// --- Chat (non-streaming) ---

func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	body, err := buildRequestBody(req)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	url := fmt.Sprintf("%s/models/%s:generateContent", p.cfg.BaseURL, req.Model)

	ctx, cancel := context.WithTimeout(ctx, providerutil.ChatRequestTimeout(req.Sampling))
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
		"tools", len(req.Tools),
		"correlation_id", cid,
	).Info("provider request issued")

	resp, err := p.unaryClient.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "google", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, geminiwire.UpstreamError(p.Name(), resp.StatusCode, bodyBytes)
	}

	var geminiResp geminiChatResp
	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	var content string
	var toolCalls []gw.ToolCall
	if len(geminiResp.Candidates) > 0 {
		for i, part := range geminiResp.Candidates[0].Content.Parts {
			if part.Text != "" {
				content += part.Text
			}
			if part.FunctionCall != nil {
				toolCalls = append(toolCalls, part.FunctionCall.GatewayCall(i, part.ThoughtSignature))
			}
		}
	}

	msg := gw.Message{Role: gw.RoleAssistant, ToolCalls: toolCalls}
	if content != "" || len(toolCalls) == 0 {
		msg.Content = []gw.ContentPart{gw.Text(content)}
	}

	finish := geminiResp.finishReason()
	if len(toolCalls) > 0 && (finish == "" || finish == "stop") {
		finish = "tool_calls"
	}
	if finish == "" {
		finish = "stop"
	}

	usage := geminiResp.UsageMetadata.ToUsage()

	return gw.NewChatResponse(fmt.Sprintf("google-%d", time.Now().Unix()), req.Model, []gw.Choice{{Index: 0, Message: msg, FinishReason: finish}}, usage), nil
}

// --- Chat (streaming) ---

func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	body, err := buildRequestBody(req)
	if err != nil {
		return err
	}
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
		"tools", len(req.Tools),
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
		return geminiwire.UpstreamError(p.Name(), resp.StatusCode, bodyBytes)
	}

	reader := bufio.NewReader(resp.Body)
	chunkID := fmt.Sprintf("google-%d", time.Now().Unix())
	nextToolID := 0
	sawFinish := false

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

			chunk := gw.NewChatChunk(chunkID, req.Model, nil)

			if len(partial.Candidates) > 0 {
				for _, part := range partial.Candidates[0].Content.Parts {
					// Text content
					if part.Text != "" {
						chunk.Choices = append(chunk.Choices, gw.ChoiceDelta{
							Index: 0,
							Delta: gw.NewMessage(gw.RoleAssistant, gw.Text(part.Text)),
						})
					}
					// Function call
					if part.FunctionCall != nil {
						msg := gw.Message{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{part.FunctionCall.GatewayCall(nextToolID, part.ThoughtSignature)}}
						nextToolID++
						chunk.Choices = append(chunk.Choices, gw.ChoiceDelta{
							Index: 0,
							Delta: msg,
						})
					}
				}
			}

			// Gemini also sends terminal candidates with no content parts,
			// and a blocked prompt arrives as promptFeedback alone.
			if finish := partial.finishReason(); finish != "" {
				if finish == "stop" && nextToolID > 0 {
					finish = "tool_calls"
				}
				sawFinish = true
				chunk.Choices = append(chunk.Choices, gw.ChoiceDelta{Index: 0, Delta: gw.Message{Role: gw.RoleAssistant}, FinishReason: finish})
			}

			// Add usage from chunk if available
			if partial.UsageMetadata.TotalTokenCount > 0 {
				usage := partial.UsageMetadata.ToUsage()
				chunk.Usage = &usage
			}

			if len(chunk.Choices) > 0 || chunk.Usage != nil {
				if err := onChunk(chunk); err != nil {
					return err
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
	}
	if !sawFinish {
		// Cut off before a finish reason: an aborted stream, not a
		// completed one.
		return geminiwire.ErrStreamTruncated(p.Name())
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

	if resp.StatusCode >= 400 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return gw.EmbeddingsResponse{}, geminiwire.UpstreamError(p.Name(), resp.StatusCode, bodyBytes)
	}

	var geminiResp struct {
		Usage struct {
			Prompt *int `json:"promptTokenCount"`
		} `json:"usageMetadata"`
		Embedding struct {
			Values []float64 `json:"values"`
		} `json:"embedding"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&geminiResp); err != nil {
		return gw.EmbeddingsResponse{}, err
	}

	if len(geminiResp.Embedding.Values) == 0 {
		return gw.EmbeddingsResponse{}, fmt.Errorf("%s embedding response contained no values", p.Name())
	}
	return gw.EmbeddingsResponse{Embedding: geminiResp.Embedding.Values, Model: req.Model, Usage: gw.EmbeddingUsage(geminiResp.Usage.Prompt)}, nil
}

// applySamplingWindow adds the nucleus and top-k controls Gemini accepts under
// generationConfig. Both are camelCase there, unlike the OpenAI-shaped APIs.
func applySamplingWindow(genConfig map[string]interface{}, sampling gw.SamplingParams) {
	if sampling.TopP > 0 || sampling.TopPConfigured {
		genConfig["topP"] = sampling.TopP
	}
	if sampling.TopK != nil {
		genConfig["topK"] = *sampling.TopK
	}
}

// ApplyThinkingConfig adds Gemini's generationConfig.thinkingConfig for the
// request's reasoning controls. Exported so the Vertex AI adapter, which
// speaks the same generateContent format for Gemini models, sends the same
// thinking controls as the Gemini API adapter.
func ApplyThinkingConfig(config map[string]interface{}, sampling gw.SamplingParams) {
	applyThinkingConfig(config, sampling)
}

func applyThinkingConfig(config map[string]interface{}, sampling gw.SamplingParams) {
	thinking := make(map[string]interface{})
	if sampling.ReasoningEffort != "" {
		thinking["thinkingLevel"] = strings.ToLower(strings.TrimSpace(sampling.ReasoningEffort))
	} else if sampling.ReasoningBudget != nil {
		thinking["thinkingBudget"] = *sampling.ReasoningBudget
	} else if sampling.ReasoningEnabled != nil {
		if *sampling.ReasoningEnabled {
			thinking["thinkingBudget"] = -1
		} else {
			thinking["thinkingBudget"] = 0
		}
	}
	if len(thinking) > 0 {
		config["thinkingConfig"] = thinking
	}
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

// Gemini selects functions through toolConfig rather than OpenAI tool_choice.
func geminiToolConfig(choice interface{}) map[string]interface{} {
	return geminiwire.ToolConfig(choice)
}
