package fnexec

import (
	"context"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
)

func TestParseExecutionResult_SuccessJSON(t *testing.T) {
	res := ParseExecutionResult(`{"__result__":{"ok":true}}`, "", 0, false)
	if !res.Success {
		t.Fatalf("expected success, got %+v", res)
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
	res := ParseExecutionResult("", "", 0, true)
	if res.Success {
		t.Fatalf("expected timeout failure")
	}
	if res.ErrorType != isolation.ErrorTypeTimeout {
		t.Fatalf("expected timeout error type, got %s", res.ErrorType)
	}
}

func TestParseExecutionResult_OOM(t *testing.T) {
	res := ParseExecutionResult("", "killed", 137, false)
	if res.Success || res.ErrorType != isolation.ErrorTypeOOM {
		t.Fatalf("expected OOM error, got %+v", res)
	}
}

func TestParseExecutionResult_Syntax(t *testing.T) {
	res := ParseExecutionResult("", "SyntaxError: unexpected token", 1, false)
	if res.Success || res.ErrorType != isolation.ErrorTypeSyntax {
		t.Fatalf("expected syntax error, got %+v", res)
	}
}

func TestParseExecutionResult_NonZeroExit(t *testing.T) {
	res := ParseExecutionResult("", "boom on stderr", 1, false)
	if res.Success {
		t.Fatalf("expected failure on non-zero exit")
	}
	if res.ErrorType != isolation.ErrorTypeRuntime {
		t.Fatalf("expected runtime error type, got %s", res.ErrorType)
	}
	if res.Error != "boom on stderr" {
		t.Fatalf("expected stderr surfaced as error, got %q", res.Error)
	}
}

func TestParseExecutionResult_PlainStdoutFallback(t *testing.T) {
	res := ParseExecutionResult("just some text", "", 0, false)
	if !res.Success {
		t.Fatalf("expected success")
	}
	if res.Result != "just some text" {
		t.Fatalf("expected raw stdout fallback, got %#v", res.Result)
	}
}

func TestSupportsRuntime(t *testing.T) {
	for _, rt := range []isolation.Runtime{isolation.RuntimeNodeJS20, isolation.RuntimeDeno, isolation.RuntimePython3} {
		if !SupportsRuntime(rt) {
			t.Fatalf("expected %s supported", rt)
		}
	}
	if SupportsRuntime(isolation.Runtime("go")) {
		t.Fatalf("expected 'go' unsupported")
	}
}

// scriptExecer records writes/execs and returns a scripted result for the
// final runtime command (identified by a non-mkdir/non-install command).
type scriptExecer struct {
	mu        sync.Mutex
	writes    map[string][]byte
	runStdout string
	execCmds  [][]string
}

func newScriptExecer(runStdout string) *scriptExecer {
	return &scriptExecer{writes: map[string][]byte{}, runStdout: runStdout}
}

func (e *scriptExecer) Exec(_ context.Context, cmd ExecCall) (*ExecOutcome, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.execCmds = append(e.execCmds, cmd.Command)
	// The runtime command is the one that carries the wrapper path.
	joined := strings.Join(cmd.Command, " ")
	if strings.Contains(joined, "wrapper.") {
		return &ExecOutcome{Stdout: e.runStdout, ExitCode: 0}, nil
	}
	return &ExecOutcome{ExitCode: 0}, nil
}

func (e *scriptExecer) WriteFile(_ context.Context, path string, content []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.writes[path] = content
	return nil
}

func (e *scriptExecer) wroteSuffix(suffix string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for p := range e.writes {
		if strings.HasSuffix(p, suffix) {
			return true
		}
	}
	return false
}

func TestDispatch_NodeHappyPath(t *testing.T) {
	ex := newScriptExecer(`{"__result__":"hi"}`)
	req := isolation.ExecutionRequest{
		RequestID: "req-1",
		Runtime:   isolation.RuntimeNodeJS20,
		Code:      "export default () => 'hi'",
		TimeoutMS: 5000,
	}
	res := Dispatch(context.Background(), ex, "/tmp/function", false, req)
	if !res.Success {
		t.Fatalf("expected success, got %+v", res)
	}
	if res.Result != "hi" {
		t.Fatalf("expected result 'hi', got %#v", res.Result)
	}
	if !ex.wroteSuffix("function.mjs") {
		t.Fatalf("expected code file written")
	}
	if !ex.wroteSuffix("wrapper.mjs") {
		t.Fatalf("expected wrapper written")
	}
}

func TestParseExecutionResult_ObjectWithoutResultKey(t *testing.T) {
	// A user-printed JSON object without __result__ must not be mistaken
	// for the wrapper envelope; the wrapper's real result line wins.
	res := ParseExecutionResult("{\"log\":\"hi\"}\n{\"__result__\":42}", "", 0, false)
	if !res.Success {
		t.Fatalf("expected success")
	}
	if got, ok := res.Result.(float64); !ok || got != 42 {
		t.Fatalf("expected result 42, got %#v", res.Result)
	}
}

func TestParseExecutionResult_DirectForm(t *testing.T) {
	res := ParseExecutionResult(`{"success":false,"error":"boom"}`, "", 0, false)
	if res.Success {
		t.Fatalf("expected failure from direct form")
	}
	if res.Error != "boom" {
		t.Fatalf("expected error 'boom', got %q", res.Error)
	}
}

func TestDispatch_UniqueScratchDirPerCall(t *testing.T) {
	ex := newScriptExecer(`{"__result__":"ok"}`)
	req := isolation.ExecutionRequest{
		RequestID: "same-id",
		Runtime:   isolation.RuntimeNodeJS20,
		Code:      "x",
		TimeoutMS: 1000,
	}
	Dispatch(context.Background(), ex, "/tmp/function", false, req)
	Dispatch(context.Background(), ex, "/tmp/function", false, req)

	dirs := map[string]bool{}
	ex.mu.Lock()
	for p := range ex.writes {
		if strings.HasSuffix(p, "function.mjs") {
			dirs[path.Dir(p)] = true
		}
	}
	ex.mu.Unlock()
	if len(dirs) != 2 {
		t.Fatalf("same RequestID must still get distinct scratch dirs, got %d: %v", len(dirs), dirs)
	}
}

func TestDispatch_UnsupportedRuntime(t *testing.T) {
	ex := newScriptExecer("")
	req := isolation.ExecutionRequest{RequestID: "r", Runtime: isolation.Runtime("rust"), Code: "x", TimeoutMS: 1000}
	res := Dispatch(context.Background(), ex, "/tmp/function", false, req)
	if res.Success {
		t.Fatalf("expected failure for unsupported runtime")
	}
}
