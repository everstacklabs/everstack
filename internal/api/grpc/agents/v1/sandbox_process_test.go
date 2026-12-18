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
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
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
	root                    string
	fileReads, boundedReads atomic.Int32
	launches                chan []string
}

func (b *processHistoryTestBackend) Name() string { return "process-history-test" }

func (b *processHistoryTestBackend) guestPath(s string) string {
	return strings.ReplaceAll(s, processSessionRoot, b.root)
}

func (b *processHistoryTestBackend) WriteFile(_ context.Context, _, path string, content []byte) error {
	return os.WriteFile(b.guestPath(path), []byte(b.guestPath(string(content))), 0o600)
}

func (b *processHistoryTestBackend) ReadFile(_ context.Context, _, path string) ([]byte, error) {
	b.fileReads.Add(1)
	return os.ReadFile(b.guestPath(path))
}

func (b *processHistoryTestBackend) Exec(ctx context.Context, _ string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	if req.Command[0] == "head" {
		b.boundedReads.Add(1)
	}
	if b.launches != nil {
		b.launches <- req.Command
	}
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
			if !tc.async && (backend.fileReads.Load() != 1 || backend.boundedReads.Load() != 0) {
				t.Fatalf("sync read the log %d times and issued %d extra head calls", backend.fileReads.Load(), backend.boundedReads.Load())
			}

			deadline := time.Now().Add(6 * time.Second)
			var rows []loghistory.Row
			for time.Now().Before(deadline) {
				rows = store.Rows()
				if slices.ContainsFunc(rows, func(row loghistory.Row) bool { return row.Stream == loghistory.StreamExit }) {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
			if len(rows) < 3 || len(rows) > 5 || rows[1].Line != output || rows[len(rows)-1].Stream != loghistory.StreamExit {
				t.Fatalf("expected one command block with guest output and exit, got %d rows", len(rows))
			}
			for _, row := range rows {
				if row.TenantID != tenantID || row.SandboxID != sandboxID || row.SessionID != sandboxSession ||
					row.BlockID != rows[0].BlockID || row.Command != command || row.Source != loghistory.SourceProcess {
					t.Fatalf("incorrect identity, command or block in history row %+v", row)
				}
			}
			if code := rows[len(rows)-1].ExitCode; code == nil || *code != 7 {
				t.Fatal("history did not record exit status 7")
			}
		})
	}
}

func TestProcessSessionAsyncLaunchWithoutHistory(t *testing.T) {
	const session = "process-session"
	backend := &processHistoryTestBackend{root: t.TempDir(), launches: make(chan []string, 1)}
	if err := os.Mkdir(filepath.Join(backend.root, session), 0o700); err != nil {
		t.Fatal(err)
	}
	mgr := sandbox.NewManager(backend, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { _ = mgr.DestroyAll(context.Background()) })
	mgr.SeedInstancesForTest(map[string]*sandbox.Instance{
		"sbx-a": {ID: "sbx-a", Status: sandbox.StatusRunning, Config: sandbox.InstanceConfig{TenantID: "tenant-a"}},
	})
	s := &Server{sandboxMgr: mgr}
	req := httptest.NewRequest(http.MethodPost, "/exec", strings.NewReader(`{"command":"true","run_async":true}`)).
		WithContext(verifiedTenantCtx("tenant-a"))
	req = mux.SetURLVars(req, map[string]string{"sandbox_id": "sbx-a", "exec_session_id": session})
	w := httptest.NewRecorder()
	s.HandleProcessSessionExec(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("got HTTP %d", w.Code)
	}
	var response struct {
		CommandID string `json:"command_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	path := processSessionDir(session) + "/" + response.CommandID
	want := []string{"sh", "-c", "nohup sh " + path + ".sh >/dev/null 2>&1 & echo $!"}
	if got := <-backend.launches; !reflect.DeepEqual(got, want) {
		t.Fatalf("launcher = %q, want the origin/master argv %q", got, want)
	}
}

func TestProcessSessionAsyncPIDCanKillCommandWithHistory(t *testing.T) {
	const session = "process-session"
	backend := &processHistoryTestBackend{root: t.TempDir()}
	if err := os.Mkdir(filepath.Join(backend.root, session), 0o700); err != nil {
		t.Fatal(err)
	}
	mgr := sandbox.NewManager(backend, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { _ = mgr.DestroyAll(context.Background()) })
	mgr.SeedInstancesForTest(map[string]*sandbox.Instance{
		"sbx-a": {ID: "sbx-a", Status: sandbox.StatusRunning, Config: sandbox.InstanceConfig{TenantID: "tenant-a"}},
	})
	mem := &loghistory.MemStore{}
	rec := loghistory.NewRecorder(mem, loghistory.Options{FlushInterval: 5 * time.Millisecond})
	t.Cleanup(rec.Close)
	mgr.SetLogHistoryRecorder(rec)

	s := &Server{sandboxMgr: mgr}
	body, err := json.Marshal(map[string]any{"command": `printf '%s\n' "$$"; exec sleep 20`, "run_async": true})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/exec", bytes.NewReader(body)).WithContext(verifiedTenantCtx("tenant-a"))
	req = mux.SetURLVars(req, map[string]string{"sandbox_id": "sbx-a", "exec_session_id": session})
	w := httptest.NewRecorder()
	s.HandleProcessSessionExec(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("got HTTP %d", w.Code)
	}
	var response struct {
		CommandID string `json:"command_id"`
		PID       string `json:"pid"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	path := backend.guestPath(processSessionDir(session) + "/" + response.CommandID)
	var pid int
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(path + ".log")
		if err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
			if pid > 1 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 1 {
		t.Fatal("command did not publish its PID")
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Kill(); err != nil {
		t.Fatal(err)
	}
	if strconv.Itoa(pid) != response.PID {
		t.Fatalf("response PID %q did not identify the running command", response.PID)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, row := range mem.Rows() {
			if row.Stream == loghistory.StreamExit {
				if row.ExitCode == nil || *row.ExitCode != 137 {
					t.Fatal("history did not record the command's SIGKILL status")
				}
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("detached supervisor did not write an exit marker after SIGKILL")
}
