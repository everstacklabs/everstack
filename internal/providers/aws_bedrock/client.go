package aws_bedrock

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	bedrockdocument "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	bedrocktypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/providers/ratelimit"
)

type Provider struct {
	cfg    Config
	client bedrockAPI
}

func NewProvider(cfg Config) (*Provider, error) {
	if cfg.Client != nil {
		return &Provider{cfg: cfg, client: cfg.Client}, nil
	}

	var awsCfg aws.Config
	var explicit func(*bedrockruntime.Options)
	var err error
	if cfg.Credential == "" {
		awsCfg, err = awsconfig.LoadDefaultConfig(context.Background(), awsconfig.WithRegion(cfg.Region))
		if err != nil {
			return nil, fmt.Errorf("load aws config: %w", err)
		}
	} else {
		awsCfg.Region = cfg.Region
		explicit, err = credentialOptions(strings.TrimSpace(cfg.Credential), awsCfg)
		if err != nil {
			return nil, err
		}
	}
	client := bedrockruntime.NewFromConfig(awsCfg, func(o *bedrockruntime.Options) {
		// Apply after the SDK's environment bearer-token resolution.
		if explicit != nil {
			explicit(o)
		}
		if strings.TrimSpace(cfg.BaseURL) != "" {
			o.BaseEndpoint = aws.String(strings.TrimRight(cfg.BaseURL, "/"))
		}
		// The AWS SDK brings its own HTTP client, which would skip the guard
		// on a tenant-chosen endpoint.
		if httpclient.PublicEndpointsRequired() {
			o.HTTPClient = httpclient.Unary()
		}
	})

	return &Provider{cfg: cfg, client: client}, nil
}

func (p *Provider) Name() string { return "aws-bedrock" }

func (p *Provider) SupportsModel(model string) bool {
	if len(p.cfg.SupportedModels) == 0 {
		return strings.Contains(strings.ToLower(model), ".") || strings.Contains(strings.ToLower(model), "arn:")
	}
	model = strings.ToLower(model)
	for _, m := range p.cfg.SupportedModels {
		if strings.ToLower(m) == model {
			return true
		}
	}
	return false
}

func (p *Provider) Chat(ctx context.Context, req gw.ChatCompletionRequest) (gw.ChatCompletionResponse, error) {
	input, err := p.buildConverseInput(req)
	if err != nil {
		return gw.ChatCompletionResponse{}, err
	}

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", p.Name(),
		"model", req.Model,
		"stream", false,
		"tools", len(req.Tools),
		"correlation_id", cid,
	).Info("provider request issued")

	resp, err := p.client.Converse(ctx, input)
	if err != nil {
		return gw.ChatCompletionResponse{}, typedError(p.Name(), err)
	}

	return p.toGatewayResponse(resp, req.Model), nil
}

func (p *Provider) ChatStream(ctx context.Context, req gw.ChatCompletionRequest, onChunk func(gw.ChatResponseChunk) error) error {
	input, err := p.buildConverseStreamInput(req)
	if err != nil {
		return err
	}

	cid := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"provider", p.Name(),
		"model", req.Model,
		"stream", true,
		"tools", len(req.Tools),
		"correlation_id", cid,
	).Info("provider stream request issued")

	resp, err := p.client.ConverseStream(ctx, input)
	if err != nil {
		return typedError(p.Name(), err)
	}
	defer resp.GetStream().Close()
	// An exception before anything reached the caller is reported with
	// its upstream status, like a failed ConverseStream call; once output
	// has been sent the error is returned as is.
	emitted := false
	emit := func(c gw.ChatResponseChunk) error {
		emitted = true
		return onChunk(c)
	}

	type partialToolCall struct {
		id   string
		name string
		args strings.Builder
	}
	toolCalls := map[int32]*partialToolCall{}
	var usage *gw.Usage
	finishReason := "stop"

	for event := range resp.GetStream().Events() {
		switch ev := event.(type) {
		case *bedrocktypes.ConverseStreamOutputMemberContentBlockStart:
			idx := aws.ToInt32(ev.Value.ContentBlockIndex)
			switch start := ev.Value.Start.(type) {
			case *bedrocktypes.ContentBlockStartMemberToolUse:
				toolCalls[idx] = &partialToolCall{
					id:   aws.ToString(start.Value.ToolUseId),
					name: aws.ToString(start.Value.Name),
				}
			}
		case *bedrocktypes.ConverseStreamOutputMemberContentBlockDelta:
			idx := aws.ToInt32(ev.Value.ContentBlockIndex)
			switch delta := ev.Value.Delta.(type) {
			case *bedrocktypes.ContentBlockDeltaMemberText:
				if delta.Value == "" {
					continue
				}
				if err := emit(gw.ChatResponseChunk{
					ID:      fmt.Sprintf("bedrock-%d", time.Now().UnixNano()),
					Created: time.Now().UTC(),
					Model:   req.Model,
					Choices: []gw.ChoiceDelta{{
						Index: 0,
						Delta: gw.Message{Role: gw.RoleAssistant, Content: []gw.ContentPart{gw.Text(delta.Value)}},
					}},
				}); err != nil {
					return err
				}
			case *bedrocktypes.ContentBlockDeltaMemberToolUse:
				if tc := toolCalls[idx]; tc != nil && delta.Value.Input != nil {
					tc.args.WriteString(aws.ToString(delta.Value.Input))
				}
			}
		case *bedrocktypes.ConverseStreamOutputMemberContentBlockStop:
			idx := aws.ToInt32(ev.Value.ContentBlockIndex)
			if tc := toolCalls[idx]; tc != nil {
				if err := emit(gw.ChatResponseChunk{
					ID:      fmt.Sprintf("bedrock-%d", time.Now().UnixNano()),
					Created: time.Now().UTC(),
					Model:   req.Model,
					Choices: []gw.ChoiceDelta{{
						Index: 0,
						Delta: gw.Message{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{
							ID:   tc.id,
							Type: "function",
							Function: gw.ToolCallFunction{
								Name:      tc.name,
								Arguments: tc.args.String(),
							},
						}}},
						FinishReason: "tool_calls",
					}},
				}); err != nil {
					return err
				}
				delete(toolCalls, idx)
			}
		case *bedrocktypes.ConverseStreamOutputMemberMessageStop:
			finishReason = mapStopReason(ev.Value.StopReason)
		case *bedrocktypes.ConverseStreamOutputMemberMetadata:
			usage = usageFromBedrock(ev.Value.Usage)
			ratelimit.GlobalMonitor.Update(ratelimit.RateLimitInfo{Provider: p.Name(), Model: req.Model})
		}
	}
	if err := resp.GetStream().Err(); err != nil {
		if !emitted {
			return typedError(p.Name(), err)
		}
		return err
	}
	return onChunk(gw.ChatResponseChunk{
		ID:      fmt.Sprintf("bedrock-%d", time.Now().UnixNano()),
		Created: time.Now().UTC(),
		Model:   req.Model,
		Choices: []gw.ChoiceDelta{{
			Index:        0,
			Delta:        gw.Message{Role: gw.RoleAssistant},
			FinishReason: finishReason,
		}},
		Usage: usage,
	})
}

func (p *Provider) Embed(ctx context.Context, req gw.EmbeddingsRequest) (gw.EmbeddingsResponse, error) {
	return gw.EmbeddingsResponse{}, gw.ErrNotSupported{Operation: "embed", Provider: p.Name()}
}

func (p *Provider) buildConverseInput(req gw.ChatCompletionRequest) (*bedrockruntime.ConverseInput, error) {
	messages, system, err := p.convertMessages(req.Messages)
	if err != nil {
		return nil, err
	}
	tools, err := toolConfig(req.Tools, req.ToolChoice, messages)
	if err != nil {
		return nil, err
	}
	return &bedrockruntime.ConverseInput{
		ModelId:         aws.String(req.Model),
		Messages:        messages,
		System:          system,
		InferenceConfig: inferenceConfig(req.Sampling),
		ToolConfig:      tools,
		RequestMetadata: stringMap(req.Metadata),
	}, nil
}

func (p *Provider) buildConverseStreamInput(req gw.ChatCompletionRequest) (*bedrockruntime.ConverseStreamInput, error) {
	messages, system, err := p.convertMessages(req.Messages)
	if err != nil {
		return nil, err
	}
	tools, err := toolConfig(req.Tools, req.ToolChoice, messages)
	if err != nil {
		return nil, err
	}
	return &bedrockruntime.ConverseStreamInput{
		ModelId:         aws.String(req.Model),
		Messages:        messages,
		System:          system,
		InferenceConfig: inferenceConfig(req.Sampling),
		ToolConfig:      tools,
		RequestMetadata: stringMap(req.Metadata),
	}, nil
}

func (p *Provider) convertMessages(msgs []gw.Message) ([]bedrocktypes.Message, []bedrocktypes.SystemContentBlock, error) {
	bedrockMessages := make([]bedrocktypes.Message, 0, len(msgs))
	system := make([]bedrocktypes.SystemContentBlock, 0, 1)
	for _, msg := range msgs {
		if msg.Role == gw.RoleSystem {
			for _, part := range msg.Content {
				if part.Text != nil && *part.Text != "" {
					system = append(system, &bedrocktypes.SystemContentBlockMemberText{Value: *part.Text})
				}
			}
			continue
		}

		if msg.ToolCallID != "" {
			resultText := textFromContent(msg.Content)
			bedrockMessages = append(bedrockMessages, bedrocktypes.Message{
				Role: bedrocktypes.ConversationRoleUser,
				Content: []bedrocktypes.ContentBlock{&bedrocktypes.ContentBlockMemberToolResult{Value: bedrocktypes.ToolResultBlock{
					ToolUseId: aws.String(msg.ToolCallID),
					Content:   []bedrocktypes.ToolResultContentBlock{&bedrocktypes.ToolResultContentBlockMemberText{Value: resultText}},
				}}},
			})
			continue
		}

		content := make([]bedrocktypes.ContentBlock, 0, len(msg.Content)+len(msg.ToolCalls))
		for _, part := range msg.Content {
			if part.Type == "image_url" && part.ImageURL != nil {
				image, err := imageBlock(*part.ImageURL)
				if err != nil {
					return nil, nil, err
				}
				content = append(content, image)
				continue
			}
			if part.Text != nil && *part.Text != "" {
				content = append(content, &bedrocktypes.ContentBlockMemberText{Value: *part.Text})
			}
		}
		for _, tc := range msg.ToolCalls {
			input := map[string]interface{}{}
			if strings.TrimSpace(tc.Function.Arguments) != "" {
				if err := json.Unmarshal([]byte(tc.Function.Arguments), &input); err != nil {
					input = map[string]interface{}{"raw": tc.Function.Arguments}
				}
			}
			content = append(content, &bedrocktypes.ContentBlockMemberToolUse{Value: bedrocktypes.ToolUseBlock{
				ToolUseId: aws.String(tc.ID),
				Name:      aws.String(tc.Function.Name),
				Input:     bedrockdocument.NewLazyDocument(input),
			}})
		}
		if len(content) == 0 {
			continue
		}
		bedrockMessages = append(bedrockMessages, bedrocktypes.Message{Role: convertRole(msg.Role), Content: content})
	}
	return bedrockMessages, system, nil
}

func (p *Provider) toGatewayResponse(resp *bedrockruntime.ConverseOutput, model string) gw.ChatCompletionResponse {
	msg := gw.Message{Role: gw.RoleAssistant}
	if out, ok := resp.Output.(*bedrocktypes.ConverseOutputMemberMessage); ok {
		for _, part := range out.Value.Content {
			switch block := part.(type) {
			case *bedrocktypes.ContentBlockMemberText:
				if block.Value != "" {
					msg.Content = append(msg.Content, gw.Text(block.Value))
				}
			case *bedrocktypes.ContentBlockMemberToolUse:
				args, _ := json.Marshal(block.Value.Input)
				msg.ToolCalls = append(msg.ToolCalls, gw.ToolCall{
					ID:   aws.ToString(block.Value.ToolUseId),
					Type: "function",
					Function: gw.ToolCallFunction{
						Name:      aws.ToString(block.Value.Name),
						Arguments: string(args),
					},
				})
			}
		}
	}
	finishReason := mapStopReason(resp.StopReason)
	if len(msg.ToolCalls) > 0 {
		finishReason = "tool_calls"
	}
	return gw.ChatCompletionResponse{
		ID:      fmt.Sprintf("bedrock-%d", time.Now().UnixNano()),
		Created: time.Now().UTC(),
		Model:   model,
		Choices: []gw.Choice{{Index: 0, Message: msg, FinishReason: finishReason}},
		Usage:   derefUsage(resp.Usage),
	}
}

func convertRole(role gw.MessageRole) bedrocktypes.ConversationRole {
	if role == gw.RoleAssistant {
		return bedrocktypes.ConversationRoleAssistant
	}
	return bedrocktypes.ConversationRoleUser
}

func inferenceConfig(s gw.SamplingParams) *bedrocktypes.InferenceConfiguration {
	conf := &bedrocktypes.InferenceConfiguration{}
	if s.MaxCompletionTokens > 0 {
		v := int32(s.MaxCompletionTokens)
		conf.MaxTokens = &v
	} else if s.MaxTokens > 0 {
		v := int32(s.MaxTokens)
		conf.MaxTokens = &v
	}
	if s.Temperature > 0 || s.TemperatureConfigured {
		v := float32(s.Temperature)
		conf.Temperature = &v
	}
	if s.TopP > 0 || s.TopPConfigured {
		v := float32(s.TopP)
		conf.TopP = &v
	}
	if len(s.Stop) > 0 {
		conf.StopSequences = s.Stop
	}
	if conf.MaxTokens == nil && conf.Temperature == nil && conf.TopP == nil && len(conf.StopSequences) == 0 {
		return nil
	}
	return conf
}

// toolConfig builds the Converse toolConfig, with tool_choice mapped to
// auto, any or tool. Converse has no "none" choice
// (https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_ToolChoice.html),
// so "none" omits the tools. A history requiring tool declarations
// cannot be combined with that choice.
func toolConfig(tools []gw.ToolDefinition, choice interface{}, history []bedrocktypes.Message) (*bedrocktypes.ToolConfiguration, error) {
	if choice == "none" {
		if hasToolBlocks(history) {
			return nil, invalidRequest("Bedrock cannot disable tool calls while replaying tool history")
		}
		return nil, nil
	}
	if len(tools) == 0 {
		return nil, nil
	}
	var toolChoice bedrocktypes.ToolChoice
	switch c := choice.(type) {
	case string:
		switch c {
		case "auto":
			toolChoice = &bedrocktypes.ToolChoiceMemberAuto{}
		case "required":
			toolChoice = &bedrocktypes.ToolChoiceMemberAny{}
		}
	case map[string]interface{}:
		if fn, ok := c["function"].(map[string]interface{}); ok {
			if name, ok := fn["name"].(string); ok && name != "" {
				toolChoice = &bedrocktypes.ToolChoiceMemberTool{Value: bedrocktypes.SpecificToolChoice{Name: aws.String(name)}}
			}
		}
	}
	out := &bedrocktypes.ToolConfiguration{Tools: make([]bedrocktypes.Tool, 0, len(tools))}
	for _, tool := range tools {
		out.Tools = append(out.Tools, &bedrocktypes.ToolMemberToolSpec{Value: bedrocktypes.ToolSpecification{
			Name:        aws.String(tool.Function.Name),
			Description: aws.String(tool.Function.Description),
			InputSchema: &bedrocktypes.ToolInputSchemaMemberJson{Value: bedrockdocument.NewLazyDocument(tool.Function.Parameters)},
		}})
	}
	out.ToolChoice = toolChoice
	return out, nil
}

func hasToolBlocks(messages []bedrocktypes.Message) bool {
	for _, m := range messages {
		for _, block := range m.Content {
			switch block.(type) {
			case *bedrocktypes.ContentBlockMemberToolUse, *bedrocktypes.ContentBlockMemberToolResult:
				return true
			}
		}
	}
	return false
}

// imageBlock converts a base64 data URL into a Converse image block.
// ImageSource takes raw bytes or an S3 location, never an http(s) URL
// (https://docs.aws.amazon.com/bedrock/latest/APIReference/API_runtime_ImageSource.html),
// and the gateway does not fetch URLs itself, so remote URLs are rejected.
// Errors never echo the URL, which may be signed.
func imageBlock(imageURL string) (bedrocktypes.ContentBlock, error) {
	if !strings.HasPrefix(imageURL, "data:") {
		return nil, invalidRequest("Bedrock does not accept image URLs: send the image as a base64 data URL (data:image/png;base64,...)")
	}
	header, data, ok := strings.Cut(strings.TrimPrefix(imageURL, "data:"), ",")
	media, encoded := strings.CutSuffix(header, ";base64")
	if !ok || !encoded {
		return nil, invalidRequest("image data URLs must be base64 encoded (data:<type>;base64,<data>)")
	}
	var format bedrocktypes.ImageFormat
	switch strings.ToLower(media) {
	case "image/png":
		format = bedrocktypes.ImageFormatPng
	case "image/jpeg", "image/jpg":
		format = bedrocktypes.ImageFormatJpeg
	case "image/gif":
		format = bedrocktypes.ImageFormatGif
	case "image/webp":
		format = bedrocktypes.ImageFormatWebp
	default:
		return nil, invalidRequest("Bedrock accepts png, jpeg, gif or webp images, got %q", media)
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, invalidRequest("image data URL is not valid base64")
	}
	return &bedrocktypes.ContentBlockMemberImage{Value: bedrocktypes.ImageBlock{
		Format: format,
		Source: &bedrocktypes.ImageSourceMemberBytes{Value: raw},
	}}, nil
}

func stringMap(metadata map[string]interface{}) map[string]string {
	if len(metadata) == 0 {
		return nil
	}
	out := make(map[string]string, len(metadata))
	for k, v := range metadata {
		out[k] = fmt.Sprint(v)
	}
	return out
}

func textFromContent(parts []gw.ContentPart) string {
	var b strings.Builder
	for _, part := range parts {
		if part.Text != nil {
			b.WriteString(*part.Text)
		}
	}
	return b.String()
}

func mapStopReason(reason bedrocktypes.StopReason) string {
	switch string(reason) {
	case "tool_use":
		return "tool_calls"
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "content_filtered", "guardrail_intervened":
		return "content_filter"
	default:
		return "stop"
	}
}

func usageFromBedrock(usage *bedrocktypes.TokenUsage) *gw.Usage {
	if usage == nil {
		return nil
	}
	u := derefUsage(usage)
	return &u
}

func derefUsage(usage *bedrocktypes.TokenUsage) gw.Usage {
	if usage == nil {
		return gw.Usage{}
	}
	freshInput := int(aws.ToInt32(usage.InputTokens))
	cacheRead := int(aws.ToInt32(usage.CacheReadInputTokens))
	cacheWrite := int(aws.ToInt32(usage.CacheWriteInputTokens))
	prompt := freshInput + cacheRead + cacheWrite
	completion := int(aws.ToInt32(usage.OutputTokens))
	total := prompt + completion
	gwUsage := gw.Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: total}
	if cacheRead > 0 || cacheWrite > 0 {
		gwUsage.PromptDetails = &gw.TokenDetails{
			CachedTokens:     cacheRead + cacheWrite,
			CacheReadTokens:  cacheRead,
			CacheWriteTokens: cacheWrite,
		}
	}
	return gwUsage
}
