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
	_, err := ToolResultName([]gw.Message{{Role: gw.RoleTool, ToolCallID: "call_401"}}, 0)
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
