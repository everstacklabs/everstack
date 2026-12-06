package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
)

// The test backend runs the process-session scaffold against a temporary
// guest filesystem so exit markers and output come from the real script.
type processHistoryTestBackend struct {
	countingSandboxBackend
	root string
}

func (b processHistoryTestBackend) Name() string { return "process-history-test" }

func (b processHistoryTestBackend) guestPath(s string) string {
	return strings.ReplaceAll(s, processSessionRoot, b.root)
}

func (b processHistoryTestBackend) WriteFile(_ context.Context, _, path string, content []byte) error {
	return os.WriteFile(b.guestPath(path), []byte(b.guestPath(string(content))), 0o600)
}

func (b processHistoryTestBackend) ReadFile(_ context.Context, _, path string) ([]byte, error) {
	return os.ReadFile(b.guestPath(path))
}

func (b processHistoryTestBackend) Exec(ctx context.Context, _ string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	if !req.SilentLog {
		return nil, errors.New("process scaffolding should be silent")
	}
	args := make([]string, 0, len(req.Command)-1)
	for _, arg := range req.Command[1:] {
		args = append(args, b.guestPath(arg))
	}
	cmd := exec.CommandContext(ctx, req.Command[0], args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := &sandbox.ExecResult{Stdout: stdout.String(), Stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		res.ExitCode = exit.ExitCode()
		err = nil
	}
	return res, err
}

func TestProcessSessionExecCapturesHistory(t *testing.T) {
	for _, tc := range []struct {
		name   string
		async  bool
		status int
	}{
		{"sync", false, http.StatusOK},
		{"async", true, http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const processSession = "process-session"
			const sandboxSession = "sandbox-session"
			const sandboxID = "sbx-a"
			const tenantID = "tenant-a"
			const output = "process output line"
			command := "printf '" + output + "\\n'; exit 7"
			if !tc.async {
				// Large final partial line. History should keep the complete
				// prefix, while the synchronous response still has full output.
				command = "printf '" + output + "\\n'; head -c 280000 /dev/zero | tr '\\000' x; exit 7"
			}
			backend := processHistoryTestBackend{root: t.TempDir()}
			if err := os.Mkdir(filepath.Join(backend.root, processSession), 0o700); err != nil {
				t.Fatal(err)
			}
			mgr := sandbox.NewManager(&backend, sandbox.GlobalSandboxConfig{})
			t.Cleanup(func() { _ = mgr.DestroyAll(context.Background()) })
			mgr.SeedInstancesForTest(map[string]*sandbox.Instance{
				sandboxID: {ID: sandboxID, Status: sandbox.StatusRunning, LifecycleState: sandbox.LifecycleRunning,
					Config: sandbox.InstanceConfig{TenantID: tenantID, SessionID: sandboxSession}},
			})
			store := &loghistory.MemStore{}
			recorder := loghistory.NewRecorder(store, loghistory.Options{FlushInterval: 5 * time.Millisecond})
			t.Cleanup(recorder.Close)
			mgr.SetLogHistoryRecorder(recorder)
			s := &Server{sandboxMgr: mgr}

			body, err := json.Marshal(map[string]any{
				"command": command, "run_async": tc.async, "tenant_id": "tenant-forged",
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(verifiedTenantCtx(tenantID))
			req := httptest.NewRequest(http.MethodPost, "/exec", bytes.NewReader(body)).WithContext(ctx)
			req = mux.SetURLVars(req, map[string]string{"sandbox_id": sandboxID, "exec_session_id": processSession})
			res := httptest.NewRecorder()
			s.RequireSandboxOwnership(http.HandlerFunc(s.HandleProcessSessionExec)).ServeHTTP(res, req)
			cancel()
			if res.Code != tc.status {
				t.Fatalf("got HTTP %d, want %d", res.Code, tc.status)
			}
			if !tc.async && !strings.Contains(res.Body.String(), strings.Repeat("x", 280000)) {
				t.Fatal("synchronous response lost command output")
			}

			deadline := time.Now().Add(3 * time.Second)
			for len(store.Rows()) == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			recorder.Close()
			rows := store.Rows()
			if len(rows) < 3 || len(rows) > 4 || rows[1].Line != output || rows[len(rows)-1].Stream != loghistory.StreamExit {
				t.Fatalf("expected one command block with guest output and exit, got %d rows", len(rows))
			}
			for _, row := range rows {
				if row.TenantID != tenantID || row.SandboxID != sandboxID || row.SessionID != sandboxSession ||
					row.BlockID != rows[0].BlockID || row.Command != command || row.ExitCode == nil || *row.ExitCode != 7 {
					t.Fatalf("incorrect identity, command, block or exit in history row %+v", row)
				}
			}
		})
	}
}
