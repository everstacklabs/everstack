package v1

import (
	"testing"

	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// A Responses request may carry a tool with no function block (the flat
// OpenAI Responses tool shape decodes that way). Converting it must not panic.
func TestConvertProtoToResponseRequestToolWithoutFunction(t *testing.T) {
	t.Parallel()
	req := convertProtoToResponseRequest(&gatewaypb.CreateResponseRequest{
		Model: "gpt-5.5",
		Tools: []*gatewaypb.Tool{{Type: "function"}},
	})
	if len(req.Tools) != 1 || req.Tools[0].Type != "function" || req.Tools[0].Function.Name != "" {
		t.Fatalf("tools = %+v", req.Tools)
	}
}
