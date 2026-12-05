package aws_bedrock

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	bedrocktypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

type fakeBedrock struct {
	input     *bedrockruntime.ConverseInput
	err       error
	streamErr error
}

func (f *fakeBedrock) Converse(_ context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	f.input = in
	if f.err != nil {
		return nil, f.err
	}
	return &bedrockruntime.ConverseOutput{
		Output:     &bedrocktypes.ConverseOutputMemberMessage{Value: bedrocktypes.Message{Role: bedrocktypes.ConversationRoleAssistant, Content: []bedrocktypes.ContentBlock{&bedrocktypes.ContentBlockMemberText{Value: "ok"}}}},
		StopReason: bedrocktypes.StopReasonEndTurn,
	}, nil
}

func (f *fakeBedrock) ConverseStream(context.Context, *bedrockruntime.ConverseStreamInput, ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseStreamOutput, error) {
	return nil, f.streamErr
}

func chatWith(t *testing.T, f *fakeBedrock, req gw.ChatCompletionRequest) error {
	t.Helper()
	p, err := NewProvider(Config{Client: f})
	if err != nil {
		t.Fatal(err)
	}
	if req.Model == "" {
		req.Model = "anthropic.claude-3-5-sonnet-20240620-v1:0"
	}
	_, err = p.Chat(context.Background(), req)
	return err
}

var weatherTool = []gw.ToolDefinition{{Type: "function", Function: gw.ToolFunctionDef{Name: "get_weather", Parameters: map[string]interface{}{"type": "object"}}}}

func TestBedrockToolChoice(t *testing.T) {
	cases := []struct {
		choice interface{}
		check  func(*bedrocktypes.ToolConfiguration) bool
	}{
		{"auto", func(c *bedrocktypes.ToolConfiguration) bool {
			_, ok := c.ToolChoice.(*bedrocktypes.ToolChoiceMemberAuto)
			return ok
		}},
		{"required", func(c *bedrocktypes.ToolConfiguration) bool {
			_, ok := c.ToolChoice.(*bedrocktypes.ToolChoiceMemberAny)
			return ok
		}},
		{map[string]interface{}{"type": "function", "function": map[string]interface{}{"name": "get_weather"}}, func(c *bedrocktypes.ToolConfiguration) bool {
			tc, ok := c.ToolChoice.(*bedrocktypes.ToolChoiceMemberTool)
			return ok && aws.ToString(tc.Value.Name) == "get_weather"
		}},
		{"none", func(c *bedrocktypes.ToolConfiguration) bool { return c == nil }},
	}
	for _, tc := range cases {
		f := &fakeBedrock{}
		if err := chatWith(t, f, gw.ChatCompletionRequest{Tools: weatherTool, ToolChoice: tc.choice, Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}}); err != nil {
			t.Fatal(err)
		}
		if !tc.check(f.input.ToolConfig) {
			t.Errorf("tool_choice %v: toolConfig = %+v", tc.choice, f.input.ToolConfig)
		}
	}
}

func TestBedrockSendsExplicitZeroSampling(t *testing.T) {
	f := &fakeBedrock{}
	err := chatWith(t, f, gw.ChatCompletionRequest{
		Sampling: gw.SamplingParams{Temperature: 0, TemperatureConfigured: true, TopP: 0, TopPConfigured: true},
		Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	ic := f.input.InferenceConfig
	if ic == nil || ic.Temperature == nil || *ic.Temperature != 0 || ic.TopP == nil || *ic.TopP != 0 {
		t.Fatalf("inferenceConfig = %+v", ic)
	}
}

func TestBedrockImages(t *testing.T) {
	f := &fakeBedrock{}
	err := chatWith(t, f, gw.ChatCompletionRequest{Messages: []gw.Message{
		gw.NewMessage(gw.RoleUser, gw.Text("what is this"), gw.ImageURL("data:image/png;base64,aW1hZ2U=")),
	}})
	if err != nil {
		t.Fatal(err)
	}
	content := f.input.Messages[0].Content
	if len(content) != 2 {
		t.Fatalf("content = %+v", content)
	}
	img, ok := content[1].(*bedrocktypes.ContentBlockMemberImage)
	if !ok || img.Value.Format != bedrocktypes.ImageFormatPng {
		t.Fatalf("image block = %#v", content[1])
	}
	if src, ok := img.Value.Source.(*bedrocktypes.ImageSourceMemberBytes); !ok || string(src.Value) != "image" {
		t.Fatalf("image source = %#v", img.Value.Source)
	}

	for _, bad := range []string{"https://img.example/a.png", "data:image/bmp;base64,aW1hZ2U=", "data:image/png;base64,***"} {
		err := chatWith(t, &fakeBedrock{}, gw.ChatCompletionRequest{Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.ImageURL(bad))}})
		if connect.CodeOf(err) != connect.CodeInvalidArgument || strings.Contains(err.Error(), "img.example") {
			t.Fatalf("%s: err = %v", bad, err)
		}
	}
}

func TestBedrockErrorsAreTyped(t *testing.T) {
	msg := aws.String("Rate exceeded")
	cases := map[error]int{
		&bedrocktypes.ThrottlingException{Message: msg}:         429,
		&bedrocktypes.ValidationException{Message: msg}:         400,
		&bedrocktypes.AccessDeniedException{Message: msg}:       403,
		&bedrocktypes.ResourceNotFoundException{Message: msg}:   404,
		&bedrocktypes.ModelTimeoutException{Message: msg}:       408,
		&bedrocktypes.ModelNotReadyException{Message: msg}:      429,
		&bedrocktypes.ServiceUnavailableException{Message: msg}: 503,
		&bedrocktypes.InternalServerException{Message: msg}:     500,
		&bedrocktypes.ModelErrorException{Message: msg}:         424,
	}
	for upstreamErr, want := range cases {
		for _, stream := range []bool{false, true} {
			f := &fakeBedrock{err: upstreamErr, streamErr: upstreamErr}
			p, _ := NewProvider(Config{Client: f})
			req := gw.ChatCompletionRequest{Model: "m", Messages: []gw.Message{gw.NewMessage(gw.RoleUser, gw.Text("hi"))}}
			var err error
			if stream {
				err = p.ChatStream(context.Background(), req, func(gw.ChatResponseChunk) error { return nil })
			} else {
				_, err = p.Chat(context.Background(), req)
			}
			up, ok := gw.AsUpstreamError(err)
			if !ok || up.StatusCode != want || up.Provider != "aws-bedrock" || up.Message != "Rate exceeded" {
				t.Errorf("%T stream=%v: err = %v (%+v), want status %d", upstreamErr, stream, err, up, want)
			}
			if !errors.Is(err, upstreamErr) {
				t.Errorf("%T: original SDK error not kept in the chain", upstreamErr)
			}
		}
	}
}

func TestNoneWithToolHistory(t *testing.T) {
	p := &Provider{}
	req := gw.ChatCompletionRequest{Tools: weatherTool, ToolChoice: "none", Messages: []gw.Message{
		{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{{ID: "call", Function: gw.ToolCallFunction{Name: "get_weather", Arguments: "{}"}}}},
		{Role: gw.RoleTool, ToolCallID: "call", Content: []gw.ContentPart{gw.Text("sun")}},
	}}
	_, unary := p.buildConverseInput(req)
	_, stream := p.buildConverseStreamInput(req)
	for _, err := range []error{unary, stream} {
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("expected unsupported choice, got %v", err)
		}
	}
}
