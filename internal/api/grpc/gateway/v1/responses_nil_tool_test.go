package v1

import (
	"reflect"
	"testing"

	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// A Responses request may carry a tool with no function block (the flat
// OpenAI Responses tool shape decodes that way). Converting it must not panic.
// CreateResponse refuses such a tool first (validateResponseTools), so the
// conversion offers the model nothing for it.
func TestConvertProtoToResponseRequestToolWithoutFunction(t *testing.T) {
	t.Parallel()
	req := convertProtoToResponseRequest(&gatewaypb.CreateResponseRequest{
		Model: "gpt-5.5",
		Tools: []*gatewaypb.Tool{{Type: "function"}},
	})
	if len(req.Tools) != 0 {
		t.Fatalf("tools = %+v, want none offered", req.Tools)
	}
	if err := validateResponseTools(&gatewaypb.CreateResponseRequest{Tools: []*gatewaypb.Tool{{Type: "function"}}}); err == nil {
		t.Fatal("a nameless function tool was not refused")
	}
}

func TestResponsesForwardsToolChoice(t *testing.T) {
	fn := &gatewaypb.Tool{Type: "function", Function: &gatewaypb.ToolFunctionDef{Name: "get_time"}}
	for _, tc := range []struct {
		choice *gatewaypb.ToolChoice
		want   any
	}{
		{nil, nil},
		{&gatewaypb.ToolChoice{Choice: &gatewaypb.ToolChoice_Mode{Mode: "required"}}, "required"},
		{&gatewaypb.ToolChoice{Choice: &gatewaypb.ToolChoice_SpecificTool{SpecificTool: fn}}, map[string]any{"type": "function", "function": map[string]any{"name": "get_time"}}},
	} {
		got := convertProtoToResponseRequest(&gatewaypb.CreateResponseRequest{ToolChoice: tc.choice})
		if !reflect.DeepEqual(got.ToolChoice, tc.want) {
			t.Errorf("choice %v: got %#v, want %#v", tc.choice, got.ToolChoice, tc.want)
		}
	}
}
