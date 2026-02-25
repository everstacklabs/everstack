package firecracker

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
)

func TestParseExecutionResult_SuccessJSON(t *testing.T) {
	out := `{"__result__":{"ok":true}}`
	res := parseExecutionResult(out, "", 0, false)
	if !res.Success {
		t.Fatalf("expected success, got failure: %+v", res)
	}
	obj, ok := res.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("expected map result, got %T", res.Result)
	}
	if obj["ok"] != true {
		t.Fatalf("expected ok=true, got %#v", obj["ok"])
	}
}

func TestParseExecutionResult_Timeout(t *testing.T) {
	res := parseExecutionResult("", "", 0, true)
	if res.Success {
		t.Fatalf("expected timeout failure")
	}
	if res.ErrorType != isolation.ErrorTypeTimeout {
		t.Fatalf("expected timeout error type, got %s", res.ErrorType)
	}
}

func TestRuntimeRootfsFallback(t *testing.T) {
	b := &Backend{config: DefaultConfig()}
	delete(b.config.RuntimeRootfs, isolation.RuntimeNodeJS20)

	if got := b.rootfsForRuntime(isolation.RuntimeNodeJS20); got != "base" {
		t.Fatalf("expected fallback rootfs 'base', got %q", got)
	}
}
