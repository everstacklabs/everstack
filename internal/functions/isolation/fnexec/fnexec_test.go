package fnexec

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
)

// hostExecer exercises the same materialization and wrapper path that a
// sandbox backend uses, but against a test-owned temporary directory. It is
// intentionally limited to tests that do not install packages or use the
// network.
type hostExecer struct{}

func (hostExecer) Exec(ctx context.Context, call ExecCall) (*ExecOutcome, error) {
	runCtx := ctx
	cancel := func() {}
	if call.TimeoutMS > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(call.TimeoutMS)*time.Millisecond)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, call.Command[0], call.Command[1:]...)
	cmd.Dir = call.WorkDir
	cmd.Env = os.Environ()
	for key, value := range call.Env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	outcome := &ExecOutcome{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: 0,
		TimedOut: runCtx.Err() == context.DeadlineExceeded,
	}
	if err == nil {
		return outcome, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		outcome.ExitCode = exitErr.ExitCode()
		return outcome, nil
	}
	return nil, err
}

func (hostExecer) WriteFile(_ context.Context, filePath string, content []byte) error {
	return os.WriteFile(filePath, content, 0o600)
}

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
	mu          sync.Mutex
	writes      map[string][]byte
	runStdout   string
	runTimedOut bool
	execCmds    [][]string
	execCalls   []ExecCall
}

type installerExecer struct {
	call    ExecCall
	outcome *ExecOutcome
	err     error
}

type failingExecer struct{ err error }

func (e failingExecer) Exec(context.Context, ExecCall) (*ExecOutcome, error) { return nil, e.err }
func (e failingExecer) WriteFile(context.Context, string, []byte) error      { return e.err }

func (e *installerExecer) Exec(_ context.Context, call ExecCall) (*ExecOutcome, error) {
	e.call = call
	return e.outcome, e.err
}

func (*installerExecer) WriteFile(context.Context, string, []byte) error { return nil }

func newScriptExecer(runStdout string) *scriptExecer {
	return &scriptExecer{writes: map[string][]byte{}, runStdout: runStdout}
}

func (e *scriptExecer) Exec(_ context.Context, cmd ExecCall) (*ExecOutcome, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.execCmds = append(e.execCmds, cmd.Command)
	e.execCalls = append(e.execCalls, cmd)
	// The runtime command is the one that carries the wrapper path.
	joined := strings.Join(cmd.Command, " ")
	if strings.Contains(joined, "wrapper.") {
		return &ExecOutcome{Stdout: e.runStdout, ExitCode: 0, TimedOut: e.runTimedOut}, nil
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
	ex.mu.Lock()
	defer ex.mu.Unlock()
	for filePath, content := range ex.writes {
		if strings.HasSuffix(filePath, "wrapper.mjs") {
			wrapper := string(content)
			if !strings.Contains(wrapper, "createRequire") || !strings.Contains(wrapper, "loaded.handler") || !strings.Contains(wrapper, "loaded.main") {
				t.Fatalf("Node wrapper does not include CommonJS and named handler discovery: %s", wrapper)
			}
			return
		}
	}
	t.Fatal("Node wrapper was not recorded")
}

func TestInstallPackagesUsesBoundedNonInteractiveCommandsAndStderrTail(t *testing.T) {
	longStderr := strings.Repeat("x", 2500) + " useful npm failure"
	ex := &installerExecer{outcome: &ExecOutcome{ExitCode: 1, Stderr: longStderr}}
	err := installPackages(context.Background(), ex, isolation.ExecutionRequest{
		Runtime: isolation.RuntimeNodeJS20, Packages: []string{"left-pad"}, TimeoutMS: 60000,
	}, runtimeConfig{Runtime: isolation.RuntimeNodeJS20}, "/tmp/function")
	if err == nil || !strings.Contains(err.Error(), "useful npm failure") || len(strings.TrimPrefix(err.Error(), "npm install failed: ")) > 2000 {
		t.Fatalf("install error = %v", err)
	}
	command := strings.Join(ex.call.Command, " ")
	for _, flag := range []string{"--no-audit", "--no-fund", "--no-progress", "--fetch-retries=1"} {
		if !strings.Contains(command, flag) {
			t.Fatalf("npm command %q missing %q", command, flag)
		}
	}
	if ex.call.TimeoutMS >= 30000 {
		t.Fatalf("install timeout = %dms, want under 30s", ex.call.TimeoutMS)
	}
}

func TestInstallerOutputScrubsCredentials(t *testing.T) {
	packages := []string{
		"https://user:package-secret@packages.example.com/private.tgz?token=query-secret",
		"git@github.example.com:team/private.git",
	}
	raw := strings.Join([]string{
		"pip failed for " + packages[0],
		"npm ERR registry=https://user:url-secret@registry.example.com/pkg?access_token=access-secret",
		"npm ERR --token cli-secret",
		"npm ERR //registry.example.com/:_authToken=auth-secret",
		"password=plain-secret",
		"source " + packages[1],
	}, "\n")
	got := scrubInstallerOutput(raw, packages)
	for _, secret := range []string{"package-secret", "query-secret", "url-secret", "access-secret", "cli-secret", "auth-secret", "plain-secret", packages[0], packages[1]} {
		if strings.Contains(got, secret) {
			t.Fatalf("scrubbed installer output still contains %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "https://registry.example.com/pkg?access_token=[redacted]") || !strings.Contains(got, "_authToken=[redacted]") {
		t.Fatalf("scrubbed installer output = %q", got)
	}
}

func TestInstallerBackendErrorsScrubCredentials(t *testing.T) {
	packageSource := "https://user:package-secret@packages.example.com/private.tgz?token=query-secret"
	ex := &installerExecer{err: errors.New("exec failed for " + packageSource + " --token cli-secret")}
	err := installPackages(context.Background(), ex, isolation.ExecutionRequest{
		Runtime: isolation.RuntimeNodeJS20, Packages: []string{packageSource}, TimeoutMS: 5000,
	}, runtimeConfig{Runtime: isolation.RuntimeNodeJS20}, "/tmp/function")
	var infrastructureErr *InfrastructureError
	if !errors.As(err, &infrastructureErr) {
		t.Fatalf("error = %v, want InfrastructureError", err)
	}
	for _, secret := range []string{"package-secret", "query-secret", "cli-secret", packageSource} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("installer backend error still contains %q: %v", secret, err)
		}
	}
}

func TestDispatchWithOptionsReturnsInfrastructureError(t *testing.T) {
	private := "dial unix /run/containerd/private.sock: container abc123"
	result, err := DispatchWithOptions(context.Background(), failingExecer{err: errors.New(private)}, "/tmp/function", DispatchOptions{}, isolation.ExecutionRequest{
		Runtime: isolation.RuntimeNodeJS20, Code: "export default () => 1",
	})
	var infrastructureErr *InfrastructureError
	if result != nil || !errors.As(err, &infrastructureErr) || !strings.Contains(err.Error(), private) {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
	public := Dispatch(context.Background(), failingExecer{err: errors.New(private)}, "/tmp/function", false, isolation.ExecutionRequest{
		Runtime: isolation.RuntimeNodeJS20, Code: "export default () => 1",
	})
	if public == nil || public.Error != "function execution failed" || strings.Contains(public.Error, "private.sock") || strings.Contains(public.Error, "abc123") {
		t.Fatalf("public result = %+v", public)
	}
}

func TestDispatchNodeSupportsESMAndCommonJSHandlers(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	tests := []struct {
		name string
		code string
		want interface{}
	}{
		{name: "esm default", code: `export default async (input) => input.value`, want: "ok"},
		{name: "esm handler", code: `export async function handler(input) { return input.value }`, want: "ok"},
		{name: "esm main", code: `export async function main(input) { return input.value }`, want: "ok"},
		{name: "commonjs function", code: `module.exports = async (input) => input.value`, want: "ok"},
		{name: "commonjs handler", code: `exports.handler = async (input) => input.value`, want: "ok"},
		{name: "commonjs object", code: `module.exports = { kind: "object" }`, want: map[string]interface{}{"kind": "object"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := Dispatch(context.Background(), hostExecer{}, t.TempDir(), true, isolation.ExecutionRequest{
				Runtime: isolation.RuntimeNodeJS20, Code: test.code,
				Arguments: map[string]interface{}{"value": "ok"}, TimeoutMS: 5000,
			})
			if !result.Success || !reflect.DeepEqual(result.Result, test.want) {
				t.Fatalf("Dispatch() = %+v, want %#v", result, test.want)
			}
		})
	}
}

func TestDispatchNodeReportsThrownTenantError(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	result := Dispatch(context.Background(), hostExecer{}, t.TempDir(), true, isolation.ExecutionRequest{
		Runtime: isolation.RuntimeNodeJS20, Code: `module.exports = async () => { throw new Error("tenant boom") }`, TimeoutMS: 5000,
	})
	if result.Success || result.ErrorType != isolation.ErrorTypeRuntime || !strings.Contains(result.Error, "tenant boom") {
		t.Fatalf("Dispatch() = %+v", result)
	}
}

func TestDispatchPythonSupportsLegacyHandlerShapes(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	for name, code := range map[string]string{
		"handler":       "def handler(input):\n    return input['value']\n",
		"async handler": "async def handler(input):\n    return input['value']\n",
		"main":          "def main(input):\n    return input['value']\n",
		"default":       "def default(input):\n    return input['value']\n",
	} {
		t.Run(name, func(t *testing.T) {
			result := Dispatch(context.Background(), hostExecer{}, t.TempDir(), true, isolation.ExecutionRequest{
				Runtime: isolation.RuntimePython3, Code: code,
				Arguments: map[string]interface{}{"value": "ok"}, TimeoutMS: 5000,
			})
			if !result.Success || result.Result != "ok" {
				t.Fatalf("Dispatch() = %+v", result)
			}
		})
	}
}

func TestDispatchRejectsPackagesWithoutNetworkBeforeInstallOrRuntime(t *testing.T) {
	ex := newScriptExecer("")
	result := Dispatch(context.Background(), ex, "/tmp/function", false, isolation.ExecutionRequest{
		Runtime: isolation.RuntimePython3, Code: "def handler(args): return args", Packages: []string{"requests"}, NetworkMode: isolation.NetworkDeny,
	})
	if result.Success || result.ErrorType != isolation.ErrorTypeSetup || !strings.Contains(result.Error, "has no network access") {
		t.Fatalf("result = %+v", result)
	}
	for _, call := range ex.execCmds {
		joined := strings.Join(call, " ")
		if strings.Contains(joined, "pip install") || strings.Contains(joined, "wrapper.py") {
			t.Fatalf("unexpected execution after denied package preflight: %q", joined)
		}
	}
}

func TestDispatchWithOptionsWrapsRuntimeAndCleansScratch(t *testing.T) {
	ex := newScriptExecer(`{"__result__":"hi"}`)
	req := isolation.ExecutionRequest{
		RequestID: "req-timeout",
		Runtime:   isolation.RuntimeNodeJS20,
		Code:      "export default () => 'hi'",
		TimeoutMS: 1501,
	}
	res, err := DispatchWithOptions(context.Background(), ex, "/tmp/function", DispatchOptions{
		CleanupOnExit:   true,
		UseGuestTimeout: true,
	}, req)
	if err != nil {
		t.Fatalf("DispatchWithOptions() error = %v", err)
	}
	if !res.Success {
		t.Fatalf("expected success, got %+v", res)
	}

	ex.mu.Lock()
	defer ex.mu.Unlock()
	var runtimeCall, cleanupCall *ExecCall
	for i := range ex.execCalls {
		call := &ex.execCalls[i]
		if strings.Contains(strings.Join(call.Command, " "), "wrapper.mjs") {
			runtimeCall = call
		}
		if len(call.Command) >= 2 && call.Command[0] == "rm" && call.Command[1] == "-rf" {
			cleanupCall = call
		}
	}
	if runtimeCall == nil || len(runtimeCall.Command) < 5 {
		t.Fatalf("runtime call = %+v", runtimeCall)
	}
	if got := strings.Join(runtimeCall.Command[:4], " "); got != "timeout -k 2 2" {
		t.Fatalf("runtime prefix = %q, want timeout -k 2 2", got)
	}
	if cleanupCall == nil || len(cleanupCall.Command) != 3 || !strings.HasPrefix(cleanupCall.Command[2], "/tmp/function/") {
		t.Fatalf("cleanup call = %+v", cleanupCall)
	}
}

func TestTimedOutDispatchSkipsGuestCleanupForEnvironmentRetirement(t *testing.T) {
	ex := newScriptExecer("")
	ex.runTimedOut = true
	result, err := DispatchWithOptions(context.Background(), ex, "/tmp/function", DispatchOptions{CleanupOnExit: true}, isolation.ExecutionRequest{
		Runtime: isolation.RuntimeNodeJS20, Code: "export default () => new Promise(() => {})", TimeoutMS: 3000,
	})
	if err != nil {
		t.Fatalf("DispatchWithOptions() error = %v", err)
	}
	if result.ErrorType != isolation.ErrorTypeTimeout {
		t.Fatalf("result = %+v", result)
	}
	for _, call := range ex.execCmds {
		if len(call) >= 2 && call[0] == "rm" {
			t.Fatalf("timeout waited for guest cleanup: %v", call)
		}
	}
}

func TestDispatchKeepsExistingRuntimeCommandByDefault(t *testing.T) {
	ex := newScriptExecer(`{"__result__":"hi"}`)
	res := Dispatch(context.Background(), ex, "/tmp/function", false, isolation.ExecutionRequest{
		RequestID: "req-default",
		Runtime:   isolation.RuntimeNodeJS20,
		Code:      "export default () => 'hi'",
		TimeoutMS: 1501,
	})
	if !res.Success {
		t.Fatalf("expected success, got %+v", res)
	}
	ex.mu.Lock()
	defer ex.mu.Unlock()
	for _, call := range ex.execCalls {
		if strings.Contains(strings.Join(call.Command, " "), "wrapper.mjs") && call.Command[0] == "timeout" {
			t.Fatalf("default dispatch unexpectedly wrapped command: %v", call.Command)
		}
	}
}

func TestDispatch_ProjectFilesAndNamedExport(t *testing.T) {
	ex := newScriptExecer(`{"__result__":5}`)
	req := isolation.ExecutionRequest{
		RequestID: "project-1",
		Runtime:   isolation.RuntimeDeno,
		Files: []isolation.SourceFile{
			{Path: "src/math.ts", Content: []byte("export const add = (a, b) => a + b;\n")},
			{Path: "src/main.ts", Content: []byte("import { add } from './math.ts';\nexport const calculate = ({a, b}) => add(a, b);\n"), Mode: 0o755},
		},
		Entrypoint: "src/main.ts",
		Export:     "calculate",
		Arguments:  map[string]interface{}{"a": 2, "b": 3},
		TimeoutMS:  5000,
	}
	res := Dispatch(context.Background(), ex, "/workspace/.everstack/invocations", false, req)
	if !res.Success || res.Result != float64(5) {
		t.Fatalf("Dispatch() = %+v, want result 5", res)
	}
	if !ex.wroteSuffix("src/math.ts") || !ex.wroteSuffix("src/main.ts") {
		t.Fatalf("project files were not materialized: %+v", ex.writes)
	}

	ex.mu.Lock()
	defer ex.mu.Unlock()
	var runtimeCall *ExecCall
	for i := range ex.execCalls {
		if strings.Contains(strings.Join(ex.execCalls[i].Command, " "), "wrapper.ts") {
			runtimeCall = &ex.execCalls[i]
			break
		}
	}
	if runtimeCall == nil {
		t.Fatal("runtime command was not executed")
	}
	joined := strings.Join(runtimeCall.Command, " ")
	if !strings.Contains(joined, "src/main.ts") || !strings.Contains(joined, "calculate") {
		t.Fatalf("runtime command = %q, want entrypoint and named export", joined)
	}
	if !strings.Contains(joined, "--allow-read="+runtimeCall.WorkDir) {
		t.Fatalf("runtime command = %q, want Deno read scope confined to workdir %q", joined, runtimeCall.WorkDir)
	}
	foundExecutableMode := false
	for _, call := range ex.execCalls {
		if len(call.Command) >= 3 && call.Command[0] == "chmod" && call.Command[1] == "755" && strings.HasSuffix(call.Command[2], "src/main.ts") {
			foundExecutableMode = true
		}
	}
	if !foundExecutableMode {
		t.Fatalf("project file mode was not materialized: %+v", ex.execCmds)
	}
}

func TestDispatch_ExecutesMultiFileProjects(t *testing.T) {
	tests := []struct {
		name       string
		binary     string
		runtime    isolation.Runtime
		files      []isolation.SourceFile
		entrypoint string
		export     string
	}{
		{
			name:    "node",
			binary:  "node",
			runtime: isolation.RuntimeNodeJS20,
			files: []isolation.SourceFile{
				{Path: "src/math.js", Content: []byte("export const add = (a, b) => a + b;\n")},
				{Path: "src/main.js", Content: []byte("import { add } from './math.js';\nexport const calculate = ({ a, b }) => add(a, b);\n")},
			},
			entrypoint: "src/main.js",
			export:     "calculate",
		},
		{
			name:    "python",
			binary:  "python3",
			runtime: isolation.RuntimePython3,
			files: []isolation.SourceFile{
				{Path: "src/math_helper.py", Content: []byte("def add(a, b):\n    return a + b\n")},
				{Path: "src/main.py", Content: []byte("from math_helper import add\n\ndef calculate(args):\n    return add(args['a'], args['b'])\n")},
			},
			entrypoint: "src/main.py",
			export:     "calculate",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := exec.LookPath(tt.binary); err != nil {
				t.Skipf("%s is not installed", tt.binary)
			}
			res := Dispatch(context.Background(), hostExecer{}, t.TempDir(), true, isolation.ExecutionRequest{
				RequestID:  "integration",
				Runtime:    tt.runtime,
				Files:      tt.files,
				Entrypoint: tt.entrypoint,
				Export:     tt.export,
				Arguments:  map[string]interface{}{"a": 2, "b": 3},
				// This integration test starts the host runtime cold while the full
				// repository suite is running. Timeout behavior is covered separately.
				TimeoutMS: 30_000,
			})
			if !res.Success || res.Result != float64(5) {
				t.Fatalf("Dispatch() = %+v, want result 5", res)
			}
		})
	}
}

func TestDispatch_KeepsArgumentsOutOfProcessArguments(t *testing.T) {
	ex := newScriptExecer(`{"__result__":"ok"}`)
	secret := "sensitive-api-token"
	res := Dispatch(context.Background(), ex, "/tmp/function", false, isolation.ExecutionRequest{
		RequestID: "private-args", Runtime: isolation.RuntimePython3,
		Code: "def handler(args): return 'ok'", Export: "handler",
		Arguments: map[string]interface{}{"token": secret}, TimeoutMS: 1000,
	})
	if !res.Success {
		t.Fatalf("Dispatch() = %+v", res)
	}
	ex.mu.Lock()
	defer ex.mu.Unlock()
	for _, call := range ex.execCalls {
		if strings.Contains(strings.Join(call.Command, " "), secret) {
			t.Fatalf("function arguments leaked into process argv: %q", call.Command)
		}
	}
	foundProtectedArgs := false
	for filePath, content := range ex.writes {
		if strings.HasSuffix(filePath, "/.everstack/args.json") && strings.Contains(string(content), secret) {
			foundProtectedArgs = true
		}
	}
	if !foundProtectedArgs {
		t.Fatalf("arguments were not written to the protected invocation file: %+v", ex.writes)
	}
}

func TestDispatch_ProjectRejectsUnsafeEntrypoint(t *testing.T) {
	ex := newScriptExecer("")
	res := Dispatch(context.Background(), ex, "/tmp/function", false, isolation.ExecutionRequest{
		RequestID:  "unsafe",
		Runtime:    isolation.RuntimePython3,
		Files:      []isolation.SourceFile{{Path: "main.py", Content: []byte("def handler(args): return args")}},
		Entrypoint: "../main.py",
		TimeoutMS:  1000,
	})
	if res.Success || !strings.Contains(res.Error, "entrypoint") {
		t.Fatalf("Dispatch() = %+v, want unsafe entrypoint failure", res)
	}
}

func TestDispatch_ProjectRejectsReservedRuntimeFiles(t *testing.T) {
	ex := newScriptExecer("")
	res := Dispatch(context.Background(), ex, "/tmp/function", false, isolation.ExecutionRequest{
		RequestID: "reserved", Runtime: isolation.RuntimePython3,
		Files: []isolation.SourceFile{
			{Path: "main.py", Content: []byte("def handler(args): return args")},
			{Path: ".everstack/args.json", Content: []byte(`{"token":"overwrite"}`)},
		},
		Entrypoint: "main.py", TimeoutMS: 1000,
	})
	if res.Success || !strings.Contains(res.Error, "reserved .everstack runtime directory") {
		t.Fatalf("Dispatch() = %+v, want reserved runtime path failure", res)
	}
}

func TestDispatch_NodeProjectDefaultsToESModules(t *testing.T) {
	ex := newScriptExecer(`{"__result__":"ok"}`)
	res := Dispatch(context.Background(), ex, "/tmp/function", false, isolation.ExecutionRequest{
		RequestID: "node-project", Runtime: isolation.RuntimeNodeJS20,
		Files: []isolation.SourceFile{
			{Path: "src/helper.js", Content: []byte("export const value = 'ok';\n")},
			{Path: "src/main.js", Content: []byte("import { value } from './helper.js';\nexport default () => value;\n")},
		},
		Entrypoint: "src/main.js", Export: "default", TimeoutMS: 1000,
	})
	if !res.Success {
		t.Fatalf("Dispatch() = %+v", res)
	}
	if !ex.wroteSuffix("package.json") {
		t.Fatal("Node project did not receive an ESM package.json")
	}
}

func TestDispatch_PythonProjectAddsEntrypointDirectoryToPythonPath(t *testing.T) {
	ex := newScriptExecer(`{"__result__":"ok"}`)
	res := Dispatch(context.Background(), ex, "/tmp/function", false, isolation.ExecutionRequest{
		RequestID: "python-project", Runtime: isolation.RuntimePython3,
		Files: []isolation.SourceFile{
			{Path: "src/helper.py", Content: []byte("value = 'ok'\n")},
			{Path: "src/main.py", Content: []byte("from helper import value\ndef handler(args): return value\n")},
		},
		Entrypoint: "src/main.py", Export: "handler", TimeoutMS: 1000,
	})
	if !res.Success {
		t.Fatalf("Dispatch() = %+v", res)
	}
	ex.mu.Lock()
	defer ex.mu.Unlock()
	for _, call := range ex.execCalls {
		if strings.Contains(strings.Join(call.Command, " "), "wrapper.py") {
			if got := call.Env["PYTHONPATH"]; !strings.HasPrefix(got, path.Join(call.WorkDir, "src")+":") {
				t.Fatalf("PYTHONPATH = %q, want entrypoint directory first", got)
			}
			return
		}
	}
	t.Fatal("Python runtime command was not executed")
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
