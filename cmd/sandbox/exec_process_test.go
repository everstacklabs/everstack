package sandbox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/cmd/sandbox"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
)

type processRequest struct {
	method string
	path   string
	header http.Header
	body   map[string]interface{}
}

type processServer struct {
	t            *testing.T
	mu           sync.Mutex
	requests     []processRequest
	execResponse map[string]interface{}
	execStatus   int
	execStarted  chan struct{}
	blockExec    bool
	execDelay    time.Duration
	status       map[string]interface{}
	logs         string
}

func (s *processServer) handler(w http.ResponseWriter, r *http.Request) {
	var body map[string]interface{}
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.t.Errorf("decode %s %s body: %v", r.Method, r.URL.Path, err)
		}
	}
	s.mu.Lock()
	s.requests = append(s.requests, processRequest{
		method: r.Method,
		path:   r.URL.Path,
		header: r.Header.Clone(),
		body:   body,
	})
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	const base = "/v1/sandbox/instances/sandbox-1/process/sessions"
	switch {
	case r.Method == http.MethodPost && r.URL.Path == base:
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"session_id":"session-1"}`))
	case r.Method == http.MethodPost && r.URL.Path == base+"/session-1/exec":
		if s.blockExec {
			close(s.execStarted)
			<-r.Context().Done()
			return
		}
		time.Sleep(s.execDelay)
		if s.execStatus != 0 {
			http.Error(w, `{"error":"exec failed"}`, s.execStatus)
			return
		}
		_ = json.NewEncoder(w).Encode(s.execResponse)
	case r.Method == http.MethodGet && r.URL.Path == base+"/session-1/commands/command-1":
		_ = json.NewEncoder(w).Encode(s.status)
	case r.Method == http.MethodGet && r.URL.Path == base+"/session-1/commands/command-1/logs":
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, s.logs)
	case r.Method == http.MethodDelete && r.URL.Path == base+"/session-1":
		_, _ = w.Write([]byte(`{"deleted":true}`))
	default:
		http.NotFound(w, r)
	}
}

func (s *processServer) snapshotRequests() []processRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]processRequest(nil), s.requests...)
}

func runSandboxExec(t *testing.T, serverURL string, args ...string) (string, string, error) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", serverURL)
	t.Setenv("EVS_API_KEY", "test-api-key")
	t.Setenv("EVS_TENANT_ID", "tenant-1")

	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(sandbox.New())
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.SetArgs(append([]string{"sandbox", "exec", "sandbox-1"}, args...))
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}

func TestExecUsesProcessSessionContract(t *testing.T) {
	fake := &processServer{
		t: t,
		execResponse: map[string]interface{}{
			"stdout":      "stdout without newline",
			"stderr":      "stderr line\n",
			"exit_code":   0,
			"timed_out":   false,
			"duration_ms": 17,
		},
	}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)

	stdout, stderr, err := runSandboxExec(t, server.URL,
		"--work-dir", "/workspace/my app",
		"--timeout-seconds", "9",
		"--env", "MODE=test value",
		"--", "printf", "%s", "hello world",
	)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if stdout != "stdout without newline" {
		t.Fatalf("stdout = %q, want exact command stdout", stdout)
	}
	if stderr != "stderr line\nexit_code=0 timed_out=false duration_ms=17\n" {
		t.Fatalf("stderr = %q, want command stderr followed by status", stderr)
	}
	if strings.Contains(stdout, "exit_code=") {
		t.Fatalf("status line leaked into stdout: %q", stdout)
	}

	requests := fake.snapshotRequests()
	wantPaths := []string{
		"POST /v1/sandbox/instances/sandbox-1/process/sessions",
		"POST /v1/sandbox/instances/sandbox-1/process/sessions/session-1/exec",
		"DELETE /v1/sandbox/instances/sandbox-1/process/sessions/session-1",
	}
	var gotPaths []string
	for _, request := range requests {
		gotPaths = append(gotPaths, request.method+" "+request.path)
		if got := request.header.Get("x-evs-api-key"); got != "test-api-key" {
			t.Errorf("%s %s x-evs-api-key = %q", request.method, request.path, got)
		}
	}
	if !reflect.DeepEqual(gotPaths, wantPaths) {
		t.Fatalf("requests = %#v, want %#v", gotPaths, wantPaths)
	}
	if got := requests[0].body["tenant_id"]; got != "tenant-1" {
		t.Errorf("create tenant_id = %#v, want tenant-1", got)
	}
	wantExecBody := map[string]interface{}{
		"command":         "'printf' '%s' 'hello world'",
		"cwd":             "/workspace/my app",
		"env":             map[string]interface{}{"MODE": "test value"},
		"run_async":       false,
		"tenant_id":       "tenant-1",
		"timeout_seconds": float64(9),
	}
	if !reflect.DeepEqual(requests[1].body, wantExecBody) {
		t.Fatalf("exec body = %#v, want %#v", requests[1].body, wantExecBody)
	}
}

func TestExecUsesSynchronousCombinedOutput(t *testing.T) {
	fake := &processServer{
		t: t,
		execResponse: map[string]interface{}{
			"output":      "combined output\n",
			"exit_code":   0,
			"timed_out":   false,
			"duration_ms": 5,
		},
	}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)

	stdout, stderr, err := runSandboxExec(t, server.URL, "--", "echo", "done")
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if stdout != "combined output\n" {
		t.Fatalf("stdout = %q, want synchronous output", stdout)
	}
	if stderr != "exit_code=0 timed_out=false duration_ms=5\n" {
		t.Fatalf("stderr = %q, want status line", stderr)
	}
}

func TestExecDeletesSessionWhenExecRequestFails(t *testing.T) {
	fake := &processServer{t: t, execStatus: http.StatusBadGateway}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)

	_, _, err := runSandboxExec(t, server.URL, "--", "false")
	if err == nil {
		t.Fatal("exec unexpectedly succeeded")
	}
	requests := fake.snapshotRequests()
	if len(requests) != 3 || requests[2].method != http.MethodDelete {
		t.Fatalf("requests = %#v, want delete after failed exec", requests)
	}
}

func TestExecDeletesSessionWhenContextCanceled(t *testing.T) {
	fake := &processServer{t: t, blockExec: true, execStarted: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_URL", server.URL)
	t.Setenv("EVS_API_KEY", "test-api-key")
	t.Setenv("EVS_TENANT_ID", "tenant-1")

	ctx, cancel := context.WithCancel(context.Background())
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(sandbox.New())
	root.SetContext(ctx)
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.SetArgs([]string{"sandbox", "exec", "sandbox-1", "--", "sleep", "30"})

	done := make(chan error, 1)
	go func() { done <- root.Execute() }()
	select {
	case <-fake.execStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("exec request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("exec error = %v, want context canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exec did not return after cancellation")
	}

	requests := fake.snapshotRequests()
	if len(requests) != 3 || requests[2].method != http.MethodDelete {
		t.Fatalf("requests = %#v, want delete after cancellation", requests)
	}
}

func TestExecJSONOutput(t *testing.T) {
	fake := &processServer{
		t: t,
		execResponse: map[string]interface{}{
			"stdout":      "out\n",
			"stderr":      "err\n",
			"exit_code":   0,
			"timed_out":   false,
			"duration_ms": 23,
		},
	}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)

	stdout, stderr, err := runSandboxExec(t, server.URL, "--output", "json", "--", "echo", "$HOME")
	if err != nil {
		t.Fatalf("exec JSON: %v", err)
	}
	if stderr != "" {
		t.Fatalf("JSON stderr = %q, want empty", stderr)
	}
	var got map[string]interface{}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, stdout)
	}
	want := map[string]interface{}{
		"command":     "'echo' '$HOME'",
		"duration_ms": float64(23),
		"exit_code":   float64(0),
		"stderr":      "err\n",
		"stdout":      "out\n",
		"timed_out":   false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON = %#v, want %#v", got, want)
	}
}

func TestExecPollsCommandAndFetchesLogs(t *testing.T) {
	fake := &processServer{
		t:            t,
		execResponse: map[string]interface{}{"command_id": "command-1", "running": true},
		status:       map[string]interface{}{"command_id": "command-1", "running": false, "exit_code": "0"},
		logs:         "combined output\n",
	}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)

	stdout, _, err := runSandboxExec(t, server.URL, "--", "echo", "done")
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if stdout != "combined output\n" {
		t.Fatalf("stdout = %q, want fetched logs", stdout)
	}
	requests := fake.snapshotRequests()
	if len(requests) != 5 || !strings.HasSuffix(requests[2].path, "/commands/command-1") || !strings.HasSuffix(requests[3].path, "/commands/command-1/logs") {
		t.Fatalf("poll requests = %#v", requests)
	}
}

func TestExecJSONPreservesRemoteExitCode(t *testing.T) {
	fake := &processServer{
		t: t,
		execResponse: map[string]interface{}{
			"stdout":      "",
			"stderr":      "failed\n",
			"exit_code":   3,
			"timed_out":   false,
			"duration_ms": 4,
		},
	}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)

	_, _, err := runSandboxExec(t, server.URL, "--output", "json", "--", "false")
	var exitErr *cmdutil.ExitCodeError
	if !errors.As(err, &exitErr) || exitErr.Code != 3 {
		t.Fatalf("exec error = %v, want exit code 3", err)
	}
}

// A synchronous exec answers only when the command ends, so --timeout (the HTTP
// timeout, 30 s by default) must not cut off a command given longer with
// --timeout-seconds.
func TestExecOutlastsAShorterRequestTimeout(t *testing.T) {
	fake := &processServer{
		t:         t,
		execDelay: 300 * time.Millisecond,
		execResponse: map[string]interface{}{
			"output": "built\n", "exit_code": 0, "timed_out": false, "duration_ms": 300,
		},
	}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)

	stdout, _, err := runSandboxExec(t, server.URL, "--timeout", "50ms", "--timeout-seconds", "1", "--", "make")
	if err != nil {
		t.Fatalf("exec with --timeout-seconds longer than --timeout: %v", err)
	}
	if stdout != "built\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}
