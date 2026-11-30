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
	cli := clientx.Default()
	return &Provider{
		cfg:         cfg,
		client:      cli,
		unaryClient: clientx.Unary(),
	}
}

// Name returns the provider name
func (p *Provider) Name() string {
	return "gemini"
}

// --- Wire types for Google Gemini API ---

type geminiPart struct {
	Text         string                  `json:"text,omitempty"`
	InlineData   *geminiwire.Blob        `json:"inlineData,omitempty"`
	FileData     *geminiwire.FileData    `json:"fileData,omitempty"`
	FunctionCall *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResp *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	Name string                 `json:"name"`
	Args map[string]interface{} `json:"args,omitempty"`
}

type geminiFunctionResponse struct {
	Name     string                 `json:"name"`
	Response map[string]interface{} `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiToolDecl struct {
	FunctionDeclarations []geminiFuncDecl `json:"functionDeclarations,omitempty"`
}

type geminiFuncDecl struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
}

type geminiChatReq struct {
	SystemInstruction *geminiContent         `json:"systemInstruction,omitempty"`
	ToolConfig        map[string]interface{} `json:"toolConfig,omitempty"`
	Contents          []geminiContent        `json:"contents"`
	Tools             []geminiToolDecl       `json:"tools,omitempty"`
	GenerationConfig  map[string]interface{} `json:"generationConfig,omitempty"`
}

type geminiChatResp struct {
	Candidates []struct {
		FinishReason string `json:"finishReason"`
		Content      struct {
			Parts []struct {
				Text         string              `json:"text,omitempty"`
				FunctionCall *geminiFunctionCall `json:"functionCall,omitempty"`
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

// convertMessages builds contents and systemInstruction. Every system
// message, wherever it appears, goes to systemInstruction in order: the
// field is the API's only place for system text.
func convertMessages(msgs []gw.Message) ([]geminiContent, *geminiContent, error) {
	out := make([]geminiContent, 0, len(msgs))
	var system *geminiContent
	for i, m := range msgs {
		if m.Role == gw.RoleSystem {
			texts, err := geminiwire.SystemText(m)
			if err != nil {
				return nil, nil, err
			}
			for _, t := range texts {
				if system == nil {
					system = &geminiContent{}
				}
				system.Parts = append(system.Parts, geminiPart{Text: t})
			}
			continue
		}
		role := convertRole(string(m.Role))

		// Tool response messages. functionResponse.name must be the
		// declared function name, resolved from the call this answers.
		if m.ToolCallID != "" {
			name, err := geminiwire.ToolResultName(msgs, i)
			if err != nil {
				return nil, nil, err
			}
			var textContent string
			for _, c := range m.Content {
				if c.Type == "text" && c.Text != nil {
					textContent = *c.Text
					break
				}
			}
			out = append(out, geminiContent{
				Role: "function",
				Parts: []geminiPart{{
					FunctionResp: &geminiFunctionResponse{
						Name:     name,
						Response: geminiwire.ToolResultResponse(textContent),
					},
				}},
			})
			continue
		}

		// Assistant message with tool calls
		if len(m.ToolCalls) > 0 {
			var parts []geminiPart
			// Add text part if present
			for _, c := range m.Content {
				if c.Type == "text" && c.Text != nil && *c.Text != "" {
					parts = append(parts, geminiPart{Text: *c.Text})
					break
				}
			}
			// Add function call parts
			for _, tc := range m.ToolCalls {
				var args map[string]interface{}
				_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
				parts = append(parts, geminiPart{
					FunctionCall: &geminiFunctionCall{
						Name: tc.Function.Name,
						Args: args,
					},
				})
			}
			out = append(out, geminiContent{Role: role, Parts: parts})
			continue
		}

		// Regular message: text and image parts in order.
		var parts []geminiPart
		for _, c := range m.Content {
			switch {
			case c.Type == "text" && c.Text != nil:
				parts = append(parts, geminiPart{Text: *c.Text})
			case c.Type == "image_url" && c.ImageURL != nil:
				blob, file, err := geminiwire.Image(*c.ImageURL, geminiwire.GeminiAPI)
				if err != nil {
					return nil, nil, err
				}
				parts = append(parts, geminiPart{InlineData: blob, FileData: file})
			}
		}
		if len(parts) == 0 {
			parts = []geminiPart{{Text: ""}}
		}
		out = append(out, geminiContent{Role: role, Parts: parts})
	}
	return out, system, nil
}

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

	contents, system, err := convertMessages(req.Messages)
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
				argsJSON, _ := json.Marshal(part.FunctionCall.Args)
				toolCalls = append(toolCalls, gw.ToolCall{
					ID:   fmt.Sprintf("call_%d", i),
					Type: "function",
					Function: gw.ToolCallFunction{
						Name:      part.FunctionCall.Name,
						Arguments: string(argsJSON),
					},
				})
			}
		}
	}

	msg := gw.NewMessage(gw.RoleAssistant, gw.Text(content))
	msg.ToolCalls = toolCalls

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
						argsJSON, _ := json.Marshal(part.FunctionCall.Args)
						if string(argsJSON) == "null" {
							argsJSON = []byte("{}")
						}
						msg := gw.NewMessage(gw.RoleAssistant, gw.Text(""))
						msg.ToolCalls = []gw.ToolCall{{
							ID:   fmt.Sprintf("call_%d", nextToolID),
							Type: "function",
							Function: gw.ToolCallFunction{
								Name:      part.FunctionCall.Name,
								Arguments: string(argsJSON),
							},
						}}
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
	return gw.EmbeddingsResponse{Embedding: geminiResp.Embedding.Values}, nil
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

// Gemini selects functions through toolConfig rather than OpenAI tool_choice.
func geminiToolConfig(choice interface{}) map[string]interface{} {
	return geminiwire.ToolConfig(choice)
}
