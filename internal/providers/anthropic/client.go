package anthropic

import (
	"bufio"
	"bytes"
	"connectrpc.com/connect"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	providerutil "github.com/everstacklabs/everstack/internal/providers"
	clientx "github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
)

type Provider struct {
	vertexEndpoint string
	baseURL        string
	apiKey         string
	version        string
	client         *http.Client
	models         map[string]struct{}
	name           string

	// unaryClient serves non-streaming calls. It omits the shared transport's
	// ResponseHeaderTimeout, which would otherwise cap total generation time,
	// since a unary upstream withholds response headers until the completion
	// is finished.
	unaryClient *http.Client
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
	name := strings.TrimSpace(cfg.ProviderName)
	if name == "" {
		name = "anthropic"
	}
	cli.Transport = attrs.NewInstrumentedTransport(cli.Transport, name)

	unary := clientx.Unary()
	unary.Transport = attrs.NewInstrumentedTransport(unary.Transport, name)

	return &Provider{baseURL: base, apiKey: cfg.APIKey, version: ver, client: cli, unaryClient: unary, models: m, name: name}
}

func (p *Provider) Name() string {
	if p.name == "" {
		return "anthropic"
	}
	return p.name
}

func (p *Provider) SupportsModel(model string) bool {
	_, ok := p.models[strings.ToLower(model)]
	return ok
}

// --- wire types ---

// cacheControl marks a block as eligible for Anthropic prompt caching.
// Stamping `cache_control: {"type": "ephemeral"}` on a content block,
// tool definition, or message tells the API to cache everything up to
// that point as a prefix; subsequent requests with the same prefix get
// `cache_read_input_tokens` charged at ~10% the regular rate.
//
// Anthropic allows up to 4 cache breakpoints per request. We use three
// in toClaude when the caller signals via req.Metadata["cache_control"]:
//   - Last tool definition (caches all tool defs)
//   - Last system block (caches tools + system prompt); without a system
//     prompt, the first user message's trailing content instead
//   - Last assistant message's trailing content (caches conversation
//     prefix up to the latest user turn)
type cacheControl struct {
	Type string `json:"type"` // "ephemeral"
}

type msg struct {
	Role    string        `json:"role"`
	Content []interface{} `json:"content"`
}

type claudeContent struct {
	Type         string        `json:"type"`
	Text         string        `json:"text,omitempty"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type claudeToolUseContent struct {
	Type         string        `json:"type"` // "tool_use"
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Input        interface{}   `json:"input"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type claudeToolResultContent struct {
	Type         string        `json:"type"` // "tool_result"
	ToolUseID    string        `json:"tool_use_id"`
	Content      string        `json:"content"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type claudeTool struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  map[string]interface{} `json:"input_schema"`
	CacheControl *cacheControl          `json:"cache_control,omitempty"`
}

type messagesReq struct {
	StopSequences    []string              `json:"stop_sequences,omitempty"`
	Model            string                `json:"model,omitempty"`
	AnthropicVersion string                `json:"anthropic_version,omitempty"`
	System           []claudeContent       `json:"system,omitempty"`
	Messages         []msg                 `json:"messages"`
	Tools            []claudeTool          `json:"tools,omitempty"`
	ToolChoice       interface{}           `json:"tool_choice,omitempty"`
	Stream           bool                  `json:"stream,omitempty"`
	MaxTokens        int                   `json:"max_tokens,omitempty"`
	Temperature      *float64              `json:"temperature,omitempty"`
	TopP             *float64              `json:"top_p,omitempty"`
	TopK             *int                  `json:"top_k,omitempty"`
	OutputConfig     *claudeOutputConfig   `json:"output_config,omitempty"`
	Thinking         *claudeThinkingConfig `json:"thinking,omitempty"`
}

type claudeOutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

type claudeThinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
	Signature string          `json:"signature,omitempty"`
	Data      string          `json:"data,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	Raw       json.RawMessage `json:"-"`
}

func (b *contentBlock) UnmarshalJSON(data []byte) error {
	type wireContentBlock contentBlock
	var decoded wireContentBlock
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*b = contentBlock(decoded)
	b.Raw = append(json.RawMessage(nil), data...)
	return nil
}

type usageBlock struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
}

type messagesResp struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	Role       string         `json:"role"`
	Content    []contentBlock `json:"content"`
	StopReason string         `json:"stop_reason,omitempty"`
	Usage      usageBlock     `json:"usage"`
}

// NewVertexMessages uses the same Messages codecs for a Vertex publisher endpoint.
func NewVertexMessages(endpoint, token string, client *http.Client) gw.ChatProvider {
	return &Provider{vertexEndpoint: endpoint, apiKey: token, name: "vertex-ai", client: client, unaryClient: client}
}

func (p *Provider) newMessagesRequest(ctx context.Context, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.messagesURL(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.vertexEndpoint != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	} else {
		req.Header.Set("x-api-key", p.apiKey)
		req.Header.Set("anthropic-version", p.version)
	}
	return req, nil
}

func (p *Provider) messagesURL() string {
	if p.vertexEndpoint != "" {
		return p.vertexEndpoint
	}
	b := strings.TrimRight(p.baseURL, "/")
	return b + "/v1/messages"
}

func (p *Provider) toClaude(req gw.ChatCompletionRequest) (messagesReq, error) {
	if p.apiKey == "" {
		return messagesReq{}, errors.New("anthropic api key not provided")
	}
	out := messagesReq{Model: req.Model, Stream: req.Stream, StopSequences: req.Sampling.Stop}
	if p.vertexEndpoint != "" {
		out.Model = ""
		out.AnthropicVersion = "vertex-2023-10-16"
	}
	switch {
	case req.Sampling.MaxTokens > 0:
		out.MaxTokens = req.Sampling.MaxTokens
	case req.Sampling.MaxCompletionTokens > 0:
		out.MaxTokens = req.Sampling.MaxCompletionTokens
	default:
		out.MaxTokens = defaultMaxTokens // Anthropic API requires max_tokens
		// budget_tokens must be below max_tokens, so a defaulted
		// max_tokens leaves room for the answer on top of the thinking
		// budget. A caller-set max_tokens is sent as given.
		if b := req.Sampling.ReasoningBudget; b != nil && *b >= out.MaxTokens {
			out.MaxTokens = *b + defaultMaxTokens
		}
	}
	if req.Sampling.Temperature > 0 || req.Sampling.TemperatureConfigured {
		temperature := req.Sampling.Temperature
		out.Temperature = &temperature
	}
	if req.Sampling.TopP > 0 || req.Sampling.TopPConfigured {
		topP := req.Sampling.TopP
		out.TopP = &topP
	}
	if req.Sampling.TopK != nil {
		topK := *req.Sampling.TopK
		out.TopK = &topK
	}
	if req.Sampling.ReasoningEffort != "" {
		out.OutputConfig = &claudeOutputConfig{Effort: req.Sampling.ReasoningEffort}
	}
	if req.Sampling.ReasoningBudget != nil && *req.Sampling.ReasoningBudget > 0 {
		out.Thinking = &claudeThinkingConfig{
			Type:         "enabled",
			BudgetTokens: *req.Sampling.ReasoningBudget,
		}
	} else if req.Sampling.ReasoningEnabled != nil {
		if *req.Sampling.ReasoningEnabled {
			out.Thinking = &claudeThinkingConfig{Type: "adaptive"}
		} else {
			out.Thinking = &claudeThinkingConfig{Type: "disabled"}
		}
	}

	// Convert tools
	for _, t := range req.Tools {
		schema := t.Function.Parameters
		if schema == nil {
			schema = map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
		}
		out.Tools = append(out.Tools, claudeTool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			InputSchema: schema,
		})
	}

	// Convert tool_choice
	if req.ToolChoice != nil {
		switch tc := req.ToolChoice.(type) {
		case string:
			switch tc {
			case "auto":
				out.ToolChoice = map[string]string{"type": "auto"}
			case "none":
				// Anthropic doesn't have a "none" tool_choice; omit tools instead
				out.Tools = nil
				out.ToolChoice = nil
			case "required":
				out.ToolChoice = map[string]string{"type": "any"}
			}
		case map[string]interface{}:
			// OpenAI format: {"type": "function", "function": {"name": "..."}}
			if fn, ok := tc["function"].(map[string]interface{}); ok {
				if name, ok := fn["name"].(string); ok {
					out.ToolChoice = map[string]string{"type": "tool", "name": name}
				}
			}
		}
	}

	if req.ParallelToolCalls != nil && !*req.ParallelToolCalls && len(out.Tools) > 0 {
		choice := map[string]interface{}{"type": "auto", "disable_parallel_tool_use": true}
		if m, ok := out.ToolChoice.(map[string]string); ok {
			for k, v := range m {
				choice[k] = v
			}
		}
		out.ToolChoice = choice
	}
	// Convert messages
	for _, m := range req.Messages {
		role := string(m.Role)

		// The Messages API takes the system prompt in the top-level system
		// parameter, not as a turn. Every system message is hoisted there
		// in order, including one that appears mid-conversation: leaving
		// it in place as a user turn could separate a tool_use turn from
		// its tool_result, which the API rejects.
		if m.Role == gw.RoleSystem {
			for _, c := range m.Content {
				if c.Type != "text" {
					return messagesReq{}, connect.NewError(connect.CodeInvalidArgument, errors.New("anthropic system messages accept text only"))
				}
				if c.Text != nil && *c.Text != "" {
					out.System = append(out.System, claudeContent{Type: "text", Text: *c.Text})
				}
			}
			continue
		}

		// Handle tool result messages: Anthropic expects these as user messages
		// with tool_result content blocks
		if role == "tool" {
			toolCallID := m.ToolCallID
			var resultText string
			for _, c := range m.Content {
				if c.Type == "text" && c.Text != nil {
					resultText += *c.Text
				}
			}
			content := []interface{}{
				claudeToolResultContent{
					Type:      "tool_result",
					ToolUseID: toolCallID,
					Content:   resultText,
				},
			}
			// Merge with previous user message if possible to avoid
			// consecutive user messages (Anthropic rejects them)
			if len(out.Messages) > 0 && out.Messages[len(out.Messages)-1].Role == "user" {
				out.Messages[len(out.Messages)-1].Content = append(
					out.Messages[len(out.Messages)-1].Content, content...)
			} else {
				out.Messages = append(out.Messages, msg{Role: "user", Content: content})
			}
			continue
		}

		if role == "assistant" {
			var parts []interface{}
			// Anthropic requires thinking and redacted_thinking blocks from the
			// preceding assistant turn to be replayed unchanged when tools are
			// used. ProviderJSON keeps those blocks native while normal text
			// remains portable across providers.
			for _, c := range m.Content {
				if native, ok := anthropicThinkingBlock(c); ok {
					parts = append(parts, native)
					continue
				}
				if c.Type == "text" && c.Text != nil {
					parts = append(parts, claudeContent{Type: "text", Text: *c.Text})
				}
			}
			// Add tool_use blocks from ToolCalls
			for _, tc := range m.ToolCalls {
				var input interface{}
				if tc.Function.Arguments != "" {
					if err := json.Unmarshal([]byte(tc.Function.Arguments), &input); err != nil {
						// If arguments aren't valid JSON, wrap as string
						input = tc.Function.Arguments
					}
				} else {
					input = map[string]interface{}{}
				}
				parts = append(parts, claudeToolUseContent{
					Type:  "tool_use",
					ID:    tc.ID,
					Name:  tc.Function.Name,
					Input: input,
				})
			}
			if len(parts) > 0 {
				out.Messages = append(out.Messages, msg{Role: "assistant", Content: parts})
			}
		} else {
			// user (and any other non-assistant role) → user
			var parts []interface{}
			for _, c := range m.Content {
				if c.Type == "image_url" && c.ImageURL != nil {
					image, err := anthropicImage(*c.ImageURL)
					if err != nil {
						return messagesReq{}, err
					}
					parts = append(parts, image)
				}
				if c.Type == "text" && c.Text != nil {
					parts = append(parts, claudeContent{Type: "text", Text: *c.Text})
				}
			}
			if len(parts) > 0 {
				out.Messages = append(out.Messages, msg{Role: "user", Content: parts})
			}
		}
	}

	// Apply cache_control breakpoints when the caller opts in via
	// req.Metadata["cache_control"] = "ephemeral". Anthropic allows up
	// to 4 breakpoints; we stamp three places where stable prefixes
	// commonly live:
	//   1. Last tool definition (caches every tool def as a prefix block).
	//   2. Last system block (caches tools + system prompt), or the first
	//      user message's trailing content when there is no system prompt.
	//   3. Last assistant message's trailing content (caches the
	//      conversation history up through the most recent assistant turn).
	// Each subsequent request with the same prefix gets the cached
	// portion charged as cache_read_input_tokens at ~10% of fresh.
	if cc, ok := req.Metadata["cache_control"]; ok {
		ccStr, _ := cc.(string)
		if ccStr == "ephemeral" {
			applyCacheBreakpoints(&out)
		}
	}
	return out, nil
}

// applyCacheBreakpoints stamps cache_control: ephemeral on the last
// tool definition, the last system block (or, without a system prompt,
// the trailing block of the first user message), and the trailing block
// of the last assistant message. Safe to call on any messagesReq; no-ops
// if a section is empty.
func applyCacheBreakpoints(out *messagesReq) {
	mark := &cacheControl{Type: "ephemeral"}

	// 1. Last tool definition.
	if n := len(out.Tools); n > 0 {
		out.Tools[n-1].CacheControl = mark
	}

	// 2. The system prompt is part of the prefix after tools, so its
	// last block caches tools + system. Without one, the first user
	// message's trailing block caches the initial setup instead.
	if n := len(out.System); n > 0 {
		out.System[n-1].CacheControl = mark
	} else {
		stampFirstUserMessage(out.Messages, mark)
	}

	// 3. Last assistant message's trailing content block. Caches the
	// conversation history including the most recent assistant turn so
	// the next user turn benefits from prefix caching.
	for i := len(out.Messages) - 1; i >= 0; i-- {
		if out.Messages[i].Role != "assistant" {
			continue
		}
		stampLastBlock(out.Messages[i].Content, mark)
		break
	}
}

func stampFirstUserMessage(messages []msg, mark *cacheControl) {
	for i := range messages {
		if messages[i].Role != "user" {
			continue
		}
		stampLastBlock(messages[i].Content, mark)
		break
	}
}

// stampLastBlock sets CacheControl on the last content block in a
// slice, regardless of which concrete type that block is. The slice
// elements are interface{} (claudeContent / claudeToolUseContent /
// claudeToolResultContent) so we type-switch.
func stampLastBlock(content []interface{}, mark *cacheControl) {
	if len(content) == 0 {
		return
	}
	idx := len(content) - 1
	switch v := content[idx].(type) {
	case claudeContent:
		v.CacheControl = mark
		content[idx] = v
	case claudeImageContent:
		v.CacheControl = mark
		content[idx] = v
	case claudeToolUseContent:
		v.CacheControl = mark
		content[idx] = v
	case claudeToolResultContent:
		v.CacheControl = mark
		content[idx] = v
	}
}

func anthropicThinkingBlock(part gw.ContentPart) (json.RawMessage, bool) {
	if part.ProviderJSON == nil || !json.Valid(*part.ProviderJSON) {
		return nil, false
	}
	var header struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(*part.ProviderJSON, &header); err != nil {
		return nil, false
	}
	if header.Type != "thinking" && header.Type != "redacted_thinking" {
		return nil, false
	}
	return append(json.RawMessage(nil), (*part.ProviderJSON)...), true
}

func anthropicNativePart(block contentBlock) gw.ContentPart {
	raw := append(json.RawMessage(nil), block.Raw...)
	return gw.ContentPart{Type: block.Type, ProviderJSON: &raw}
}

func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	wire, err := p.toClaude(req)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	b, _ := json.Marshal(wire)
	// Apply a per-request timeout for the unary call
	ctx, cancel := context.WithTimeout(ctx, providerutil.ChatRequestTimeout(req.Sampling))
	defer cancel()
	httpReq, err := p.newMessagesRequest(ctx, b)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	// Observability: log outgoing provider request
	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", p.Name(),
		"endpoint", p.messagesURL(),
		"model", req.Model,
		"stream", false,
		"correlation_id", cid,
	).Info("provider request issued")
	resp, err := p.unaryClient.Do(httpReq)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}
	defer resp.Body.Close()

	// Capture and monitor rate limit information
	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, p.Name(), req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return gw.ChatCompletionResponse{}, gw.NewUpstreamError(p.Name(), resp.StatusCode, body)
	}
	var out messagesResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	var parts []gw.ContentPart
	var toolCalls []gw.ToolCall
	for _, block := range out.Content {
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, gw.Text(block.Text))
			}
		case "tool_use":
			args := string(block.Input)
			if args == "null" || args == "" {
				args = "{}"
			}
			toolCalls = append(toolCalls, gw.ToolCall{
				ID:   block.ID,
				Type: "function",
				Function: gw.ToolCallFunction{
					Name:      block.Name,
					Arguments: args,
				},
			})
		case "thinking", "redacted_thinking":
			parts = append(parts, anthropicNativePart(block))
		}
	}

	finishReason := claudeFinishReason(out.StopReason)

	choice := gw.Choice{
		Index:        0,
		Message:      gw.Message{Role: gw.RoleAssistant, Content: parts, ToolCalls: toolCalls},
		FinishReason: finishReason,
	}
	// Anthropic's `input_tokens` field counts ONLY fresh, non-cached input
	// for this call. The cached portion lands in `cache_read_input_tokens`
	// + `cache_creation_input_tokens` but those tokens are still part of
	// the prompt sent to the model and still consume context-window space.
	//
	// OpenAI's convention (which the gw.Usage struct follows) is that
	// `prompt_tokens` is the TOTAL input — cached + fresh — with the
	// cached subset reported separately under prompt_tokens_details.
	// Normalise Anthropic to that shape so context-window gauges and
	// cross-provider rollups match reality. Without this, sessions with
	// cache_control: ephemeral (the default agent path) under-report
	// prompt size by the cached portion, which can be most of the prompt.
	cachedTokens := out.Usage.CacheReadInputTokens + out.Usage.CacheCreationInputTokens
	totalInput := out.Usage.InputTokens + cachedTokens
	usage := gw.Usage{
		PromptTokens:     totalInput,
		CompletionTokens: out.Usage.OutputTokens,
		TotalTokens:      totalInput + out.Usage.OutputTokens,
	}

	if cachedTokens > 0 {
		usage.PromptDetails = &gw.TokenDetails{
			CachedTokens:     cachedTokens,
			CacheReadTokens:  out.Usage.CacheReadInputTokens,
			CacheWriteTokens: out.Usage.CacheCreationInputTokens,
		}
	}

	return gw.NewChatResponse(out.ID, req.Model, []gw.Choice{choice}, usage), nil
}

var streamErrorStatus = map[string]int{
	"invalid_request_error": 400, "authentication_error": 401, "billing_error": 402,
	"permission_error": 403, "not_found_error": 404, "conflict_error": 409,
	"request_too_large": 413, "rate_limit_error": 429, "api_error": 500,
	"timeout_error": 504, "overloaded_error": 529,
}

func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	// Send streaming request to Anthropic and parse SSE events
	wire, err := p.toClaude(req)
	if err != nil {
		return err
	}
	wire.Stream = true
	b, _ := json.Marshal(wire)
	httpReq, err := p.newMessagesRequest(ctx, b)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// Capture and monitor rate limit information for streaming
	rateLimitInfo := ratelimit.ParseHeaders(resp.Header, p.Name(), req.Model)
	ratelimit.GlobalMonitor.Update(rateLimitInfo)

	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return gw.NewUpstreamError(p.Name(), resp.StatusCode, body)
	}

	reader := bufio.NewReader(resp.Body)
	var id, model string
	var inputTokens, outputTokens int
	var cacheReadInputTokens, cacheCreationInputTokens int
	var stopReason string

	// Track streaming tool calls: index → accumulated data
	type streamingToolCall struct {
		ID          string
		Name        string
		ArgsJSON    strings.Builder
		InitialArgs string
	}
	var activeToolCalls []streamingToolCall
	var currentBlockIndex int
	var currentBlockIsToolUse bool
	type streamingThinkingBlock struct {
		fields    map[string]interface{}
		thinking  strings.Builder
		signature strings.Builder
	}
	activeThinkingBlocks := make(map[int]*streamingThinkingBlock)
	sawMessageDelta := false
	// Thinking is billed as it is generated but emitted only when its block
	// ends; keep the metering seam told how much is buffered, so a stream
	// that breaks off mid-thinking is still estimated.
	pending := billingmeter.PendingOutputFrom(ctx)
	reportPendingThinking := func() {
		if pending == nil {
			return
		}
		n := 0
		for _, b := range activeThinkingBlocks {
			n += b.thinking.Len()
		}
		pending.SetReasoningChars(n)
	}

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
						// The prompt usage is exact from here on: hand it
						// to the metering seam, so a stream that breaks off
						// before message_delta prices its prompt on it.
						cached := cacheReadInputTokens + cacheCreationInputTokens
						pending.SetPromptUsage(inputTokens+cached, cacheReadInputTokens, cacheCreationInputTokens)
					}
				}

			case "content_block_start":
				idx, _ := m["index"].(float64)
				currentBlockIndex = int(idx)
				currentBlockIsToolUse = false
				if cb, ok := m["content_block"].(map[string]any); ok {
					cbType, _ := cb["type"].(string)
					if cbType == "tool_use" {
						currentBlockIsToolUse = true
						tcID, _ := cb["id"].(string)
						tcName, _ := cb["name"].(string)
						// Ensure slice is large enough
						for len(activeToolCalls) <= currentBlockIndex {
							activeToolCalls = append(activeToolCalls, streamingToolCall{})
						}
						activeToolCalls[currentBlockIndex] = streamingToolCall{
							ID:          tcID,
							Name:        tcName,
							InitialArgs: initialToolInput(cb["input"]),
						}
					} else if cbType == "thinking" || cbType == "redacted_thinking" {
						fields := make(map[string]interface{}, len(cb))
						for key, value := range cb {
							fields[key] = value
						}
						state := &streamingThinkingBlock{fields: fields}
						if value, ok := cb["thinking"].(string); ok {
							state.thinking.WriteString(value)
						}
						if value, ok := cb["signature"].(string); ok {
							state.signature.WriteString(value)
						}
						activeThinkingBlocks[currentBlockIndex] = state
						reportPendingThinking()
					}
				}

			case "content_block_delta":
				if delta, ok := m["delta"].(map[string]any); ok {
					deltaType, _ := delta["type"].(string)
					switch deltaType {
					case "text_delta":
						if txt, ok := delta["text"].(string); ok && txt != "" {
							d := gw.ChoiceDelta{Index: 0, Delta: gw.NewMessage(gw.RoleAssistant, gw.Text(txt))}
							if err := onChunk(gw.NewChatChunk(id, firstNonEmpty(model, req.Model), []gw.ChoiceDelta{d})); err != nil {
								return err
							}
						}
					case "input_json_delta":
						if partialJSON, ok := delta["partial_json"].(string); ok {
							idx, _ := m["index"].(float64)
							i := int(idx)
							if i < len(activeToolCalls) {
								activeToolCalls[i].ArgsJSON.WriteString(partialJSON)
							}
						}
					case "thinking_delta":
						if value, ok := delta["thinking"].(string); ok {
							idx, _ := m["index"].(float64)
							if state := activeThinkingBlocks[int(idx)]; state != nil {
								state.thinking.WriteString(value)
								reportPendingThinking()
							}
						}
					case "signature_delta":
						if value, ok := delta["signature"].(string); ok {
							idx, _ := m["index"].(float64)
							if state := activeThinkingBlocks[int(idx)]; state != nil {
								state.signature.WriteString(value)
							}
						}
					}
				}

			case "content_block_stop":
				idx, _ := m["index"].(float64)
				blockIndex := int(idx)
				if state := activeThinkingBlocks[blockIndex]; state != nil {
					if state.thinking.Len() > 0 {
						state.fields["thinking"] = state.thinking.String()
					}
					if state.signature.Len() > 0 {
						state.fields["signature"] = state.signature.String()
					}
					encoded, marshalErr := json.Marshal(state.fields)
					if marshalErr != nil {
						return fmt.Errorf("marshal anthropic thinking block: %w", marshalErr)
					}
					native := json.RawMessage(encoded)
					blockType, _ := state.fields["type"].(string)
					part := gw.ContentPart{Type: blockType, ProviderJSON: &native}
					delta := gw.ChoiceDelta{
						Index: 0,
						Delta: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{part}},
					}
					// The chunk carries the block now: it is no longer
					// pending (the seam counts it from the chunk).
					delete(activeThinkingBlocks, blockIndex)
					reportPendingThinking()
					if err := onChunk(gw.NewChatChunk(id, firstNonEmpty(model, req.Model), []gw.ChoiceDelta{delta})); err != nil {
						return err
					}
				}
				// If a tool_use block just finished, emit it as a streaming delta
				if currentBlockIsToolUse && currentBlockIndex < len(activeToolCalls) {
					tc := activeToolCalls[currentBlockIndex]
					args := tc.ArgsJSON.String()
					if args == "" {
						args = tc.InitialArgs
					}
					d := gw.ChoiceDelta{
						Index: 0,
						Delta: gw.Message{
							Role: gw.RoleAssistant,
							ToolCalls: []gw.ToolCall{{
								ID:   tc.ID,
								Type: "function",
								Function: gw.ToolCallFunction{
									Name:      tc.Name,
									Arguments: args,
								},
							}},
						},
					}
					if err := onChunk(gw.NewChatChunk(id, firstNonEmpty(model, req.Model), []gw.ChoiceDelta{d})); err != nil {
						return err
					}
					currentBlockIsToolUse = false
				}

			case "message_delta":
				sawMessageDelta = true
				// Extract stop_reason
				if deltaObj, ok := m["delta"].(map[string]any); ok {
					if sr, ok := deltaObj["stop_reason"].(string); ok {
						stopReason = sr
					}
				}

				// Extract usage from message_delta (includes output_tokens)
				if usageData, ok := m["usage"].(map[string]any); ok {
					if v, ok := usageData["output_tokens"].(float64); ok {
						outputTokens = int(v)
					}
				}

				finishReason := claudeFinishReason(stopReason)

				// Send finish reason chunk
				finishDelta := gw.ChoiceDelta{
					Index:        0,
					Delta:        gw.Message{Role: gw.RoleAssistant},
					FinishReason: finishReason,
				}
				if err := onChunk(gw.NewChatChunk(id, firstNonEmpty(model, req.Model), []gw.ChoiceDelta{finishDelta})); err != nil {
					return err
				}

				// Send a final chunk with usage data if available.
				// See the non-streaming branch above for why we add cached
				// tokens into PromptTokens: Anthropic's input_tokens is the
				// fresh-only count, but cached tokens still occupy the
				// context window, so we normalise to OpenAI's "total input"
				// semantic for cross-provider consistency.
				if inputTokens > 0 || outputTokens > 0 {
					cachedTokens := cacheReadInputTokens + cacheCreationInputTokens
					totalInput := inputTokens + cachedTokens
					usage := &gw.Usage{
						PromptTokens:     totalInput,
						CompletionTokens: outputTokens,
						TotalTokens:      totalInput + outputTokens,
					}
					if cachedTokens > 0 {
						usage.PromptDetails = &gw.TokenDetails{
							CachedTokens:     cachedTokens,
							CacheReadTokens:  cacheReadInputTokens,
							CacheWriteTokens: cacheCreationInputTokens,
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
				detail, _ := m["error"].(map[string]any)
				kind, _ := detail["type"].(string)
				// Anthropic can deliver an error event after the HTTP 200 headers.
				if status, ok := streamErrorStatus[kind]; ok {
					return gw.NewUpstreamError(p.Name(), status, []byte(payload))
				}
				if message, ok := detail["message"].(string); ok {
					return fmt.Errorf("anthropic stream error: %s", message)
				}
				return errors.New("anthropic stream error")
			}
		}
		if err != nil {
			if err == io.EOF {
				if !sawMessageDelta {
					// Cut off before the final events: an aborted stream,
					// not a completed one (its usage never arrived).
					return fmt.Errorf("anthropic stream ended before message_delta: %w", io.ErrUnexpectedEOF)
				}
				return nil
			}
			return err
		}
	}
}

func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{Embedding: nil}, gw.ErrNotImplemented("embeddings")
}

// defaultMaxTokens is sent when the caller sets no output limit: the
// Messages API requires max_tokens.
const defaultMaxTokens = 8192

// claudeFinishReason maps a Messages API stop_reason to a gateway finish
// reason (https://platform.claude.com/docs/en/build-with-claude/handling-stop-reasons).
//   - refusal: the model declined; content_filter is the OpenAI-shaped
//     reason other adapters use for a refused answer.
//   - model_context_window_exceeded: the answer is truncated, like
//     max_tokens.
//   - pause_turn: a server-tool loop paused and the turn must be resent to
//     continue. There is no gateway reason for that; length is the closest
//     (the answer is incomplete and needs a continuation).
func claudeFinishReason(stopReason string) string {
	switch stopReason {
	case "tool_use":
		return "tool_calls"
	case "max_tokens", "model_context_window_exceeded", "pause_turn":
		return "length"
	case "refusal":
		return "content_filter"
	default:
		return "stop"
	}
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

func initialToolInput(input interface{}) string {
	if input == nil {
		return "{}"
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// User image parts use the same conversion for unary and streaming requests.
type claudeImageContent struct {
	Type         string            `json:"type"`
	Source       map[string]string `json:"source"`
	CacheControl *cacheControl     `json:"cache_control,omitempty"`
}

func anthropicImage(imageURL string) (claudeImageContent, error) {
	image := claudeImageContent{Type: "image"}
	if strings.HasPrefix(imageURL, "data:") {
		header, data, ok := strings.Cut(strings.TrimPrefix(imageURL, "data:"), ",")
		media, encoded := strings.CutSuffix(header, ";base64")
		if !ok || !encoded || media == "" {
			return image, errors.New("unsupported image data URL")
		}
		image.Source = map[string]string{"type": "base64", "media_type": media, "data": data}
	} else {
		u, err := url.Parse(imageURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return image, errors.New("unsupported image URL")
		}
		image.Source = map[string]string{"type": "url", "url": imageURL}
	}
	return image, nil
}
