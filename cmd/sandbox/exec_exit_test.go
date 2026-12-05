package sandbox_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/cmd/sandbox"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
)

// Scripts must be able to rely on evs sandbox exec: it exits with the remote
// command's exit code, and its own status line never lands in stdout.
func TestExecExitsWithTheRemoteExitCode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response map[string]any
		wantCode int
	}{
		{"success", map[string]any{"stdout": "hello\n", "exit_code": 0}, 0},
		{"failure", map[string]any{"stdout": "partial\n", "stderr": "boom\n", "exit_code": 3}, 3},
		{"invalid exit", map[string]any{"stdout": "", "exit_code": 300}, 1},
		{"timeout", map[string]any{"stdout": "", "exit_code": -1, "timed_out": true}, 124},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("EVS_API_KEY", "test-api-key")
			t.Setenv("EVS_TENANT_ID", "tenant-1")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/process/sessions"):
					_, _ = w.Write([]byte(`{"session_id":"session-1"}`))
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/process/sessions/session-1/exec"):
					_ = json.NewEncoder(w).Encode(tc.response)
				case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/process/sessions/session-1"):
					_, _ = w.Write([]byte(`{"deleted":true}`))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			t.Setenv("EVS_API_URL", server.URL)

			stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
			cmd := sandbox.New()
			cmd.SetArgs([]string{"exec", "sandbox-1", "--", "run"})
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)
			err := cmd.Execute()

			var exitErr *cmdutil.ExitCodeError
			switch {
			case tc.wantCode == 0 && err != nil:
				t.Fatalf("Execute() = %v, want success", err)
			case tc.wantCode != 0 && (!errors.As(err, &exitErr) || exitErr.Code != tc.wantCode):
				t.Fatalf("Execute() = %v, want exit code %d", err, tc.wantCode)
			}
			if strings.Contains(stdout.String(), "exit_code=") {
				t.Fatalf("status line leaked into stdout: %q", stdout.String())
			}
			if !strings.Contains(stderr.String(), "exit_code=") {
				t.Fatalf("status line missing from stderr: %q", stderr.String())
			}
		})
	}
}

func TestSandboxErrorsShowTheServerMessage(t *testing.T) {
	notFound := &sandbox.APIError{Method: "POST", Path: "/v1/sandbox/instances/sb/stop", StatusCode: 404, Body: `{"error":"sandbox not found"}`}
	if got := notFound.Error(); got != "sandbox not found (HTTP 404)" {
		t.Fatalf("Error() = %q", got)
	}
	unrouted := &sandbox.APIError{Method: "POST", Path: "/v1/x", StatusCode: 404, Body: "404 page not found"}
	if got := unrouted.Error(); !strings.Contains(got, "failed with status 404") {
		t.Fatalf("Error() for an unserved route = %q", got)
	}
}
