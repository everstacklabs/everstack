package mistral

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	providerutil "github.com/everstacklabs/everstack/internal/providers"
	clientx "github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/providers/openai_compatible"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
)

// Provider implements the Mistral AI LLM provider (OpenAI-compatible)
type Provider struct {
	cfg    Config
	client *http.Client

	// unaryClient serves non-streaming calls. It omits the shared transport's
	// ResponseHeaderTimeout, which would otherwise cap total generation time,
	// since a unary upstream withholds response headers until the completion
	// is finished.
	unaryClient *http.Client
}

// NewProvider creates a new Mistral provider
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
	return "mistral"
}

// --- Wire types (OpenAI-compatible) ---

type mMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	ToolCalls  []mToolCall     `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type mToolCall struct {
	ID       string        `json:"id"`
	Type     string        `json:"type"`
	Function mToolCallFunc `json:"function"`
}

type mToolCallFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type mTool struct {
	Type     string       `json:"type"`
	Function mToolFuncDef `json:"function"`
}

type mToolFuncDef struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
}

type mChatReq struct {
	Model           string     `json:"model"`
	Messages        []mMessage `json:"messages"`
	Tools           []mTool    `json:"tools,omitempty"`
	Temperature     *float64   `json:"temperature,omitempty"`
	TopP            *float64   `json:"top_p,omitempty"`
	Stop            []string   `json:"stop,omitempty"`
	MaxTokens       int        `json:"max_tokens,omitempty"`
	ReasoningEffort string     `json:"reasoning_effort,omitempty"`
	Stream          bool       `json:"stream,omitempty"`
}

type mChatResp struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls []mToolCall     `json:"tool_calls,omitempty"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// --- Conversion helpers ---

func convertMessages(msgs []gw.Message) []mMessage {
	out := make([]mMessage, 0, len(msgs))
	for _, m := range msgs {
		mm := mMessage{Role: string(m.Role)}

		if m.ToolCallID != "" {
			mm.ToolCallID = m.ToolCallID
			mm.Role = "tool"
			mm.Content = mistralOutboundContent(m.Content)
			out = append(out, mm)
			continue
		}

		if len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
				mm.ToolCalls = append(mm.ToolCalls, mToolCall{
					ID: tc.ID, Type: tc.Type,
					Function: mToolCallFunc{Name: tc.Function.Name, Arguments: tc.Function.Arguments},
				})
			}
		}

		mm.Content = mistralOutboundContent(m.Content)
		out = append(out, mm)
	}
	return out
}

// mistralChunkTypes are the content chunk types Mistral's chat API accepts
// (ContentChunk in mistralai/client-python, src/mistralai/client/models/
// contentchunk.py at 033ba62).
var mistralChunkTypes = map[string]bool{
	"text": true, "image_url": true, "document_url": true, "reference": true, "file": true,
	"thinking": true, "input_audio": true, "resource": true, "resource_link": true,
}

// mistralNativeChunk returns a part's provider-native JSON when it is a chunk
// Mistral accepts. A part can carry another provider's native data (an
// Anthropic thinking or redacted_thinking block, the OpenAI Responses output
// sequence) after a fallback or a client replay; forwarding it would make
// Mistral refuse the request. Those are dropped, with only their type logged.
// An Anthropic thinking block shares Mistral's "thinking" type name, so a
// thinking chunk is forwarded only in Mistral's shape, whose thinking field is
// a list of chunks (Anthropic's is a string).
func mistralNativeChunk(part gw.ContentPart) (json.RawMessage, bool) {
	if part.ProviderJSON == nil || !json.Valid(*part.ProviderJSON) {
		return nil, false
	}
	var header struct {
		Type     string          `json:"type"`
		Thinking json.RawMessage `json:"thinking"`
	}
	ok := json.Unmarshal(*part.ProviderJSON, &header) == nil && mistralChunkTypes[header.Type]
	if ok && header.Type == "thinking" {
		trimmed := bytes.TrimSpace(header.Thinking)
		ok = len(trimmed) > 0 && trimmed[0] == '['
	}
	if !ok {
		logger.WithFields("part_type", part.Type).Debug("mistral: dropping a provider-native content part Mistral does not accept")
		return nil, false
	}
	return append(json.RawMessage(nil), (*part.ProviderJSON)...), true
}

func mistralOutboundContent(parts []gw.ContentPart) json.RawMessage {
	// A part Mistral does not accept never forces the chunk form; a text
	// part among them still goes out as text.
	hasNativeChunks := false
	for _, part := range parts {
		if part.Type == "image_url" && part.ImageURL != nil {
			hasNativeChunks = true
			break
		}
		if part.ProviderJSON != nil && json.Valid(*part.ProviderJSON) {
			if _, ok := mistralNativeChunk(part); ok {
				hasNativeChunks = true
				break
			}
		}
	}

	if !hasNativeChunks {
		var text strings.Builder
		for _, part := range parts {
			if part.Type == "text" && part.Text != nil {
				text.WriteString(*part.Text)
			}
		}
		encoded, _ := json.Marshal(text.String())
		return encoded
	}

	chunks := make([]json.RawMessage, 0, len(parts))
	for _, part := range parts {
		if native, ok := mistralNativeChunk(part); ok {
			chunks = append(chunks, native)
			continue
		}
		if part.Type == "text" && part.Text != nil {
			encoded, _ := json.Marshal(map[string]string{
				"type": "text",
				"text": *part.Text,
			})
			chunks = append(chunks, encoded)
		}
		if part.Type == "image_url" && part.ImageURL != nil {
			// Mistral documents image_url as a plain string (ImageURLChunk,
			// https://docs.mistral.ai/api/).
			encoded, _ := json.Marshal(map[string]string{
				"type":      "image_url",
				"image_url": *part.ImageURL,
			})
			chunks = append(chunks, encoded)
		}
	}
	encoded, _ := json.Marshal(chunks)
	return encoded
}

func mistralContentParts(content json.RawMessage, preserveStreamText bool) []gw.ContentPart {
	if len(content) == 0 || bytes.Equal(bytes.TrimSpace(content), []byte("null")) {
		return nil
	}

	var plain string
	if err := json.Unmarshal(content, &plain); err == nil {
		part := gw.Text(plain)
		if preserveStreamText {
			native, _ := json.Marshal(map[string]string{
				"type": "text",
				"text": plain,
			})
			part.ProviderJSON = rawMessagePointer(native)
		}
		return []gw.ContentPart{part}
	}

	var chunks []json.RawMessage
	if err := json.Unmarshal(content, &chunks); err != nil {
		return nil
	}

	parts := make([]gw.ContentPart, 0, len(chunks))
	for _, chunk := range chunks {
		var metadata struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(chunk, &metadata); err != nil {
			continue
		}
		native := append(json.RawMessage(nil), chunk...)
		part := gw.ContentPart{
			Type:         metadata.Type,
			ProviderJSON: &native,
		}
		if metadata.Type == "text" {
			text := metadata.Text
			part.Text = &text
		}
		parts = append(parts, part)
	}
	return parts
}

func rawMessagePointer(value json.RawMessage) *json.RawMessage {
	cloned := append(json.RawMessage(nil), value...)
	return &cloned
}

func convertTools(tools []gw.ToolDefinition) []mTool {
	if len(tools) == 0 {
		return nil
	}
	out := make([]mTool, 0, len(tools))
	for _, t := range tools {
		out = append(out, mTool{
			Type: t.Type,
			Function: mToolFuncDef{
				Name: t.Function.Name, Description: t.Function.Description, Parameters: t.Function.Parameters,
			},
		})
	}
	return out
}

// --- Chat (non-streaming) ---

func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	mReq := mChatReq{
		Model:    req.Model,
		Messages: convertMessages(req.Messages),
		Tools:    convertTools(req.Tools),
	}
	if req.Sampling.Temperature > 0 || req.Sampling.TemperatureConfigured {
		temperature := req.Sampling.Temperature
		mReq.Temperature = &temperature
	}
	if req.Sampling.TopP > 0 || req.Sampling.TopPConfigured {
		topP := req.Sampling.TopP
		mReq.TopP = &topP
	}
	mReq.MaxTokens = openai_compatible.MaxOutputTokens(req.Sampling)
	mReq.Stop = req.Sampling.Stop
	mReq.ReasoningEffort = req.Sampling.ReasoningEffort

	body, _ := json.Marshal(mReq)
	ctx, cancel := context.WithTimeout(ctx, providerutil.ChatRequestTimeout(req.Sampling))
	defer cancel()

	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/chat/completions", bytes.NewReader(body))
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "mistral",
		"endpoint", p.cfg.BaseURL+"/chat/completions",
		"model", req.Model,
		"stream", false,
		"tools", len(mReq.Tools),
		"correlation_id", cid,
	).Info("provider request issued")

	resp, err := p.unaryClient.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "mistral", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		return gw.ChatCompletionResponse{}, openai_compatible.UpstreamError("mistral", resp)
	}

	var mResp mChatResp
	if err := json.NewDecoder(resp.Body).Decode(&mResp); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	var contentParts []gw.ContentPart
	var toolCalls []gw.ToolCall
	var finishReason string
	if len(mResp.Choices) > 0 {
		finishReason = mResp.Choices[0].FinishReason
		contentParts = mistralContentParts(mResp.Choices[0].Message.Content, false)
		for _, tc := range mResp.Choices[0].Message.ToolCalls {
			toolCalls = append(toolCalls, gw.ToolCall{
				ID: tc.ID, Type: tc.Type,
				Function: gw.ToolCallFunction{Name: tc.Function.Name, Arguments: tc.Function.Arguments},
			})
		}
	}

	msg := gw.NewMessage(gw.RoleAssistant, contentParts...)
	msg.ToolCalls = toolCalls

	usage := gw.Usage{
		PromptTokens:     mResp.Usage.PromptTokens,
		CompletionTokens: mResp.Usage.CompletionTokens,
		TotalTokens:      mResp.Usage.TotalTokens,
	}

	return gw.NewChatResponse(mResp.ID, mResp.Model, []gw.Choice{{Index: 0, Message: msg, FinishReason: finishReason}}, usage), nil
}

// --- Chat (streaming) ---

func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	mReq := mChatReq{
		Model:    req.Model,
		Messages: convertMessages(req.Messages),
		Tools:    convertTools(req.Tools),
		Stream:   true,
	}
	if req.Sampling.Temperature > 0 || req.Sampling.TemperatureConfigured {
		temperature := req.Sampling.Temperature
		mReq.Temperature = &temperature
	}
	if req.Sampling.TopP > 0 || req.Sampling.TopPConfigured {
		topP := req.Sampling.TopP
		mReq.TopP = &topP
	}
	mReq.MaxTokens = openai_compatible.MaxOutputTokens(req.Sampling)
	mReq.Stop = req.Sampling.Stop
	mReq.ReasoningEffort = req.Sampling.ReasoningEffort

	body, _ := json.Marshal(mReq)
	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/chat/completions", bytes.NewReader(body))
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", "mistral",
		"endpoint", p.cfg.BaseURL+"/chat/completions",
		"model", req.Model,
		"stream", true,
		"tools", len(mReq.Tools),
		"correlation_id", cid,
	).Info("provider stream request issued")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, "mistral", req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		return openai_compatible.UpstreamError("mistral", resp)
	}

	type pendingToolCall struct {
		ID, Type, Name string
		Arguments      strings.Builder
	}
	pendingCalls := make(map[int]*pendingToolCall)

	sawFinish := false
	reader := bufio.NewReader(resp.Body)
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
			if data == "[DONE]" {
				return nil
			}

			var partial struct {
				ID      string `json:"id"`
				Model   string `json:"model"`
				Choices []struct {
					Index int `json:"index"`
					Delta struct {
						Content   json.RawMessage `json:"content"`
						ToolCalls []struct {
							Index    int    `json:"index"`
							ID       string `json:"id,omitempty"`
							Type     string `json:"type,omitempty"`
							Function struct {
								Name      string `json:"name,omitempty"`
								Arguments string `json:"arguments,omitempty"`
							} `json:"function"`
						} `json:"tool_calls,omitempty"`
					} `json:"delta"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
				Usage *struct {
					PromptTokens     int `json:"prompt_tokens"`
					CompletionTokens int `json:"completion_tokens"`
					TotalTokens      int `json:"total_tokens"`
				} `json:"usage,omitempty"`
			}
			if jsonErr := json.Unmarshal([]byte(data), &partial); jsonErr != nil {
				if err != nil {
					break
				}
				continue
			}

			chunk := gw.NewChatChunk(partial.ID, partial.Model, nil)
			if partial.Usage != nil {
				chunk.Usage = &gw.Usage{
					PromptTokens:     partial.Usage.PromptTokens,
					CompletionTokens: partial.Usage.CompletionTokens,
					TotalTokens:      partial.Usage.TotalTokens,
				}
			}

			for _, ch := range partial.Choices {
				if ch.FinishReason != "" {
					sawFinish = true
				}
				for _, tc := range ch.Delta.ToolCalls {
					pc, exists := pendingCalls[tc.Index]
					if !exists {
						pc = &pendingToolCall{}
						pendingCalls[tc.Index] = pc
					}
					if tc.ID != "" {
						pc.ID = tc.ID
					}
					if tc.Type != "" {
						pc.Type = tc.Type
					}
					if tc.Function.Name != "" {
						pc.Name = tc.Function.Name
					}
					if tc.Function.Arguments != "" {
						pc.Arguments.WriteString(tc.Function.Arguments)
					}
				}

				parts := mistralContentParts(ch.Delta.Content, true)
				msg := gw.NewMessage(gw.RoleAssistant, parts...)
				if ch.FinishReason != "" && len(pendingCalls) > 0 {
					for _, pc := range pendingCalls {
						msg.ToolCalls = append(msg.ToolCalls, gw.ToolCall{
							ID: pc.ID, Type: pc.Type,
							Function: gw.ToolCallFunction{Name: pc.Name, Arguments: pc.Arguments.String()},
						})
					}
					pendingCalls = make(map[int]*pendingToolCall)
				}

				// Mistral commonly sends finish_reason on a terminal frame with
				// no content. Forward that frame so the runtime can distinguish
				// stop, length, and tool-call completion reliably.
				if len(parts) > 0 || len(msg.ToolCalls) > 0 || ch.FinishReason != "" {
					chunk.Choices = append(chunk.Choices, gw.ChoiceDelta{
						Index: ch.Index, Delta: msg, FinishReason: ch.FinishReason,
					})
				}
			}

			if err := onChunk(chunk); err != nil {
				return err
			}
		}
		if err != nil {
			if err == io.EOF {
				if !sawFinish {
					return openai_compatible.ErrStreamTruncated("mistral")
				}
				return nil
			}
			return err
		}
	}
	if !sawFinish {
		return openai_compatible.ErrStreamTruncated("mistral")
	}
	return nil
}

// mistralFinalText accepts both the normal string content and the chunked
// response used by adjustable-reasoning models. Thinking chunks are
// intentionally omitted from Everstack's user-facing assistant text.
func mistralFinalText(content json.RawMessage) string {
	var final strings.Builder
	for _, part := range mistralContentParts(content, false) {
		if part.Type == "text" && part.Text != nil {
			final.WriteString(*part.Text)
		}
	}
	return final.String()
}

// Embed generates embeddings using Mistral
func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	mistralReq := map[string]interface{}{
		"model": req.Model,
		"input": []string{req.Input},
	}

	body, _ := json.Marshal(mistralReq)
	httpReq, _ := http.NewRequestWithContext(ctx, "POST", p.cfg.BaseURL+"/embeddings", bytes.NewReader(body))
	httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return gw.EmbeddingsResponse{}, openai_compatible.UpstreamError("mistral", resp)
	}

	var mistralResp struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&mistralResp); err != nil {
		return gw.EmbeddingsResponse{}, err
	}

	var first []float64
	if len(mistralResp.Data) > 0 {
		first = mistralResp.Data[0].Embedding
	}
	vec, err := openai_compatible.NonEmptyEmbedding("mistral", first)
	if err != nil {
		return gw.EmbeddingsResponse{}, err
	}
	return gw.EmbeddingsResponse{Embedding: vec}, nil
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
