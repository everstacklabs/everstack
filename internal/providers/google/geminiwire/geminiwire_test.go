package geminiwire

import (
	"testing"

	"connectrpc.com/connect"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/retrypolicy"
)

// A request the adapter cannot translate is the caller's to fix: it must
// not be retried, trigger key rotation, or fall back to another provider.
func TestInvalidRequestIsNotRetriedOrTreatedAsAuth(t *testing.T) {
	_, _, err := Messages([]gw.Message{{Role: gw.RoleTool, ToolCallID: "call_401"}}, GeminiAPI)
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v", connect.CodeOf(err))
	}
	if retrypolicy.IsRetryable(err) || retrypolicy.IsRateLimitError(err) {
		t.Fatalf("invalid request classified as retryable: %v", err)
	}
	if retrypolicy.IsAuthenticationError(err) {
		t.Fatalf("invalid request classified as an auth failure: %v", err)
	}
}

func TestFinishReasonAcceptsPrefixedAndBareValues(t *testing.T) {
	for in, want := range map[string]string{
		"STOP": "stop", "FINISH_REASON_STOP": "stop", "MAX_TOKENS": "length", "FINISH_REASON_MAX_TOKENS": "length",
		"SAFETY": "content_filter", "FINISH_REASON_SPII": "content_filter", "MODEL_ARMOR": "content_filter",
		"MALFORMED_FUNCTION_CALL": "malformed_function_call", "": "",
	} {
		if got := FinishReason(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestInvalidGoogleCredentialPreservesHTTPStatusAndRotates(t *testing.T) {
	for _, tc := range []struct {
		body   string
		rotate bool
	}{
		{`{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"bad credential","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"API_KEY_INVALID","domain":"googleapis.com"}]}}`, true},
		{`{"error":{"code":400,"status":"INVALID_ARGUMENT","message":"bad parameter API_KEY_INVALID"}}`, false},
	} {
		err := UpstreamError("gemini", 400, []byte(tc.body))
		up, ok := gw.AsUpstreamError(err)
		if !ok || up.StatusCode != 400 || retrypolicy.IsAuthenticationError(err) != tc.rotate {
			t.Errorf("rotate=%v want %v, err=%v", retrypolicy.IsAuthenticationError(err), tc.rotate, err)
		}
	}
}

func TestParallelToolResultIDs(t *testing.T) {
	for _, tc := range []struct {
		name           string
		calls, results []string
	}{
		{"missing result", []string{"a", "b"}, []string{"b"}},
		{"extra result", []string{"a"}, []string{"a", "b"}},
		{"repeated result", []string{"a", "b"}, []string{"a", "a"}},
		{"unknown result", []string{"a"}, []string{"b"}},
		{"ambiguous call", []string{"a", "a"}, []string{"a", "a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := gw.Message{Role: gw.RoleAssistant}
			for _, id := range tc.calls {
				caller.ToolCalls = append(caller.ToolCalls, gw.ToolCall{ID: id, Function: gw.ToolCallFunction{Name: "weather"}})
			}
			msgs := []gw.Message{caller}
			for _, id := range tc.results {
				msgs = append(msgs, gw.Message{Role: gw.RoleTool, ToolCallID: id})
			}
			if _, _, err := Messages(msgs, GeminiAPI); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("got %v, want invalid argument", err)
			}
		})
	}
}

func TestNoArgumentFunctionReplay(t *testing.T) {
	// A function call without an args field currently decodes to JSON null
	// in the gateway's tool-call history.
	call := gw.ToolCall{ID: "call_0", Function: gw.ToolCallFunction{Name: "now", Arguments: "null"}}
	msgs := []gw.Message{{Role: gw.RoleAssistant, ToolCalls: []gw.ToolCall{call}}, {Role: gw.RoleTool, ToolCallID: call.ID}}
	turns, _, err := Messages(msgs, GeminiAPI)
	if err != nil || len(turns) != 2 || turns[0].Parts[0].FunctionCall.Name != "now" {
		t.Fatalf("replaying no-argument call: turns=%+v err=%v", turns, err)
	}
}
