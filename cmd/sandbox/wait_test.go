package sandbox_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
	"github.com/creack/pty"
	"github.com/everstacklabs/everstack/cmd/sandbox"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

type startupHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
	t                      *testing.T
	creates, gets, revives atomic.Int32
	duplicate              bool
	initial                string
	states                 []string
	cancel                 context.CancelFunc
	shell                  http.HandlerFunc
}

func (h *startupHandler) CreateSandbox(_ context.Context, req *connect.Request[agentspb.CreateSandboxRequest]) (*connect.Response[agentspb.CreateSandboxResponse], error) {
	h.creates.Add(1)
	if req.Msg.GetName() != "fair-hawk" || req.Msg.GetTenantId() != "tenant-1" {
		h.t.Error("missing name or tenant")
	}
	return connect.NewResponse(&agentspb.CreateSandboxResponse{Id: "sbx_123", SessionId: "session-1", Status: h.initial, Backend: "isolated", Name: "fair-hawk"}), nil
}

func (h *startupHandler) GetSandboxInstance(ctx context.Context, req *connect.Request[agentspb.GetSandboxInstanceRequest]) (*connect.Response[agentspb.GetSandboxInstanceResponse], error) {
	i := int(h.gets.Add(1)) - 1
	if req.Msg.GetSandboxId() != "sbx_123" || req.Msg.GetTenantId() != "tenant-1" || req.Header().Get("x-evs-api-key") != "test-key" {
		h.t.Error("poll did not preserve sandbox ID, tenant and auth")
	}
	if i >= len(h.states) {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected poll"))
	}
	state := h.states[i]
	switch state {
	case "missing":
		return nil, connect.NewError(connect.CodeNotFound, errors.New("not visible yet"))
	case "denied":
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("denied"))
	case "cancel":
		h.cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	case "slow":
		<-ctx.Done()
		return nil, ctx.Err()
	}
	// A transitional public state must override the compatibility enum.
	return connect.NewResponse(&agentspb.GetSandboxInstanceResponse{Instance: &agentspb.SandboxInstance{
		Id: "sbx_123", Status: agentspb.SandboxStatus_SANDBOX_STATUS_RUNNING, State: state,
	}}), nil
}

func startupCommand(t *testing.T, h *startupHandler, args ...string) *cobra.Command {
	t.Helper()
	h.t = t
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EVS_API_KEY", "test-key")
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("EVS_TENANT_ID", "tenant-1")
	t.Setenv("EVS_OUTPUT", "")
	t.Setenv("CI", "")
	t.Setenv("TERM", "xterm")
	t.Setenv("EVS_NO_PROGRESS", "")
	path, handler := agentsconnect.NewAgentsServiceHandler(h)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	if h.shell != nil {
		mux.HandleFunc("/v1/sandbox/session-1/shell", h.shell)
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("EVS_API_URL", server.URL)
	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(sandbox.New())
	root.SetArgs(append([]string{"sandbox"}, args...))
	return root
}

func TestCreateInTerminalFollowsPublicState(t *testing.T) {
	h := &startupHandler{initial: "pending", states: []string{"starting", "started"}}
	cmd := startupCommand(t, h, "create", "--name", "fair-hawk", "--no-color", "--no-ssh")
	out, err := terminalOutput(t, cmd)
	if err != nil || h.creates.Load() != 1 || h.gets.Load() != 2 {
		t.Fatalf("unexpected requests or error %v: %q", err, out)
	}
	for _, text := range []string{"Sandbox created: sbx_123", "Ctrl+C", "⠋ Starting sandbox", "⠙ Starting sandbox", "Sandbox is running (", "Next: evs sandbox ssh sbx_123"} {
		if !strings.Contains(out, text) {
			t.Errorf("missing %q in %q", text, out)
		}
	}
	if strings.Contains(out, "\033[36m") || strings.Contains(out, "test-key") {
		t.Errorf("unexpected color or credential in %q", out)
	}
}

func terminalOutput(t *testing.T, cmd *cobra.Command) (string, error) {
	t.Helper()
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer master.Close()
	defer slave.Close()
	if cmd.InOrStdin() == os.Stdin {
		cmd.SetIn(slave)
	}
	cmd.SetOut(slave)
	cmd.SetErr(slave)
	err = cmd.Execute()
	// Read through a sentinel before closing the slave. macOS discards
	// unread PTY output on close.
	if _, writeErr := slave.Write([]byte{0}); writeErr != nil {
		t.Fatal(writeErr)
	}
	data, readErr := bufio.NewReader(master).ReadString(0)
	if readErr != nil {
		t.Fatal(readErr)
	}
	return strings.TrimSuffix(data, "\x00"), err
}

func TestCreateTerminalOutputModes(t *testing.T) {
	for _, tt := range []struct{ arg, want string }{
		{"--wait=false", "Next: evs sandbox wait sbx_123"},
		{"--json", `"pending"`},
		{"--output=yaml", "status: pending"},
	} {
		t.Run(tt.arg, func(t *testing.T) {
			h := &startupHandler{initial: "pending"}
			out, err := terminalOutput(t, startupCommand(t, h, "create", "--name", "fair-hawk", tt.arg))
			if err != nil || h.gets.Load() != 0 || !strings.Contains(out, tt.want) || strings.Contains(out, "\033") || (tt.arg != "--wait=false" && strings.Contains(out, "Next:")) {
				t.Fatalf("unexpected terminal output %q, %v", out, err)
			}
		})
	}
}

func TestSandboxStartup(t *testing.T) {
	for _, tt := range []struct {
		name, args, initial string
		states              []string
		wantCreates         int32
		wantErr             string
	}{
		{"pipe", "create --name fair-hawk", "pending", nil, 1, ""},
		{"immediate", "create --name fair-hawk --wait", "running", nil, 1, ""},
		{"legacy", "create --name fair-hawk --wait --json", "pending", []string{"missing", ""}, 1, ""},
		{"failure", "create --name fair-hawk --wait", "pending", []string{"error"}, 1, "state error"},
		{"invalid", "create --name fair-hawk --wait-timeout=0", "pending", nil, 0, "positive"},
		{"permission", "wait sbx_123", "", []string{"denied"}, 0, "denied"},
		{"stopped", "wait sbx_123", "", []string{"stopped"}, 0, "state stopped"},
		{"timeout", "create --name fair-hawk --wait --wait-timeout=250ms", "pending", []string{"slow"}, 1, "timed out"},
		{"resume", "wait sbx_123 --json", "", []string{"started"}, 0, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := &startupHandler{initial: tt.initial, states: tt.states}
			cmd := startupCommand(t, h, strings.Fields(tt.args)...)
			var out, stderr bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&stderr)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := cmd.ExecuteContext(ctx)
			if (err == nil) != (tt.wantErr == "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("got %v, want %q", err, tt.wantErr)
			}
			if h.creates.Load() != tt.wantCreates || int(h.gets.Load()) != len(tt.states) || stderr.Len() != 0 {
				t.Fatalf("creates %d, gets %d, stderr %q", h.creates.Load(), h.gets.Load(), stderr.String())
			}
			if tt.name == "pipe" && out.String() != "Sandbox created: sbx_123\nSession ID: session-1\nStatus: pending\nBackend: isolated\n" {
				t.Fatalf("pipe output changed: %q", out.String())
			}
			if strings.Contains(tt.args, "--json") {
				var obj map[string]any
				if json.Unmarshal(out.Bytes(), &obj) != nil || obj["id"] != "sbx_123" || obj["status"] != "running" {
					t.Fatalf("unexpected JSON: %s", out.String())
				}
			}
		})
	}
}

func TestInterruptStopsOnlyTheWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &startupHandler{initial: "pending", states: []string{"cancel"}, cancel: cancel}
	cmd := startupCommand(t, h, "create", "--name", "fair-hawk")
	cmd.SetContext(ctx)
	out, err := terminalOutput(t, cmd)
	var exit *cmdutil.ExitCodeError
	if !errors.As(err, &exit) || exit.Code != 130 || h.creates.Load() != 1 || h.gets.Load() != 1 || !strings.Contains(out, "Next: evs sandbox wait sbx_123") || strings.Contains(out, "sandbox ssh") {
		t.Fatalf("unexpected interrupt %v: %q", err, out)
	}
}

func TestCreateAutomaticallyOpensShell(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		immediate, explicitKey, reject bool
	}{
		{name: "wait for startup"},
		{name: "already running", immediate: true, explicitKey: true},
		{name: "rejected key", immediate: true, reject: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			public, private, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			key, err := ssh.NewPublicKey(public)
			if err != nil {
				t.Fatal(err)
			}
			block, err := ssh.MarshalPrivateKey(private, "test")
			if err != nil {
				t.Fatal(err)
			}
			var attempts atomic.Int32
			h := &startupHandler{initial: "pending", states: []string{"started"}}
			if tc.immediate {
				h.initial = "running"
				h.states = nil
			}
			h.shell = func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				q := r.URL.Query()
				raw, err := base64.StdEncoding.DecodeString(q.Get("sig"))
				var signature ssh.Signature
				if err != nil || ssh.Unmarshal(raw, &signature) != nil || key.Verify([]byte(q.Get("ts")+":sbx_123"), &signature) != nil || q.Get("fp") != ssh.FingerprintSHA256(key) {
					t.Error("shell signature did not match the created sandbox ID and key")
					w.WriteHeader(http.StatusForbidden)
					return
				}
				if h.gets.Load() != int32(len(h.states)) {
					t.Error("attached before readiness")
				}
				if tc.reject {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				if err := conn.Write(r.Context(), websocket.MessageBinary, []byte("shell-connected\n")); err != nil {
					t.Error(err)
				}
				conn.Close(websocket.StatusNormalClosure, "")
			}
			args := []string{"create", "--name", "fair-hawk"}
			keyPath := filepath.Join(t.TempDir(), "identity")
			if tc.explicitKey {
				args = append(args, "--identity-file", keyPath)
			}
			cmd := startupCommand(t, h, args...)
			if !tc.explicitKey {
				keyPath = filepath.Join(os.Getenv("HOME"), ".ssh", "id_ed25519")
			}
			if err := os.MkdirAll(filepath.Dir(keyPath), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd.SetContext(ctx)
			out, err := terminalOutput(t, cmd)
			if attempts.Load() != 1 || h.creates.Load() != 1 || ctx.Err() != nil {
				t.Fatalf("creates=%d connections=%d err=%v output=%q", h.creates.Load(), attempts.Load(), err, out)
			}
			if tc.reject {
				if err == nil || !strings.Contains(err.Error(), "authentication rejected") || !strings.Contains(out, "Next: evs sandbox ssh sbx_123") || strings.Contains(err.Error(), "sig=") {
					t.Fatalf("unexpected rejection: %v, %q", err, out)
				}
				return
			}
			if err != nil || !strings.Contains(out, "shell-connected") || strings.Contains(out, "Next:") {
				t.Fatalf("automatic attach: %v, %q", err, out)
			}
		})
	}
}

func TestCreateSkipsAutomaticShell(t *testing.T) {
	for _, mode := range []string{"--wait=false", "--no-ssh", "--ssh-enabled=false", "pipe", "--json", "--output=yaml", "ci"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"create", "--name", "fair-hawk"}
			if strings.HasPrefix(mode, "--") {
				args = append(args, mode)
			}
			cmd := startupCommand(t, &startupHandler{initial: "running"}, args...)
			if mode == "pipe" {
				cmd.SetIn(strings.NewReader("piped input"))
			}
			if mode == "ci" {
				t.Setenv("CI", "true")
			}
			out, err := terminalOutput(t, cmd)
			if err != nil || strings.Contains(out, "Opening shell") {
				t.Fatalf("unexpected shell: %v, %q", err, out)
			}
		})
	}
}

func TestCreateWithoutSSHKeyKeepsSandbox(t *testing.T) {
	h := &startupHandler{initial: "running"}
	out, err := terminalOutput(t, startupCommand(t, h, "create", "--name", "fair-hawk"))
	if err == nil || !strings.Contains(err.Error(), "no SSH key found") || h.creates.Load() != 1 || !strings.Contains(out, "Next: evs sandbox ssh sbx_123") {
		t.Fatalf("missing key: %v, %q", err, out)
	}
}

func (h *startupHandler) GetSandboxSSHInfo(_ context.Context, req *connect.Request[agentspb.GetSandboxSSHInfoRequest]) (*connect.Response[agentspb.GetSandboxSSHInfoResponse], error) {
	return connect.NewResponse(&agentspb.GetSandboxSSHInfoResponse{SandboxId: "sbx_123", Status: "stopped"}), nil
}

func (h *startupHandler) ListSandboxInstances(_ context.Context, req *connect.Request[agentspb.ListSandboxInstancesRequest]) (*connect.Response[agentspb.ListSandboxInstancesResponse], error) {
	page := &agentspb.ListSandboxInstancesResponse{Instances: []*agentspb.SandboxInstance{{Id: "sbx_123", Name: "fair-hawk"}}, Total: 1}
	if h.duplicate {
		page.Total = 2
		if req.Msg.GetOffset() == 1 {
			page.Instances[0].Id = "sbx_456"
		}
	}
	return connect.NewResponse(page), nil
}

func (h *startupHandler) ReviveSandbox(_ context.Context, req *connect.Request[agentspb.ReviveSandboxRequest]) (*connect.Response[agentspb.ReviveSandboxResponse], error) {
	h.revives.Add(1)
	if req.Msg.GetSandboxId() != "sbx_123" || req.Msg.GetTenantId() != "tenant-1" {
		h.t.Error("wrong sandbox or tenant")
	}
	return connect.NewResponse(&agentspb.ReviveSandboxResponse{Instance: &agentspb.SandboxInstance{Id: "sbx_123", State: "starting"}}), nil
}

func TestStartByName(t *testing.T) {
	for _, verb := range []string{"start", "revive", "wake"} {
		h := &startupHandler{}
		cmd := startupCommand(t, h, verb, "fair-hawk")
		out, err := terminalOutput(t, cmd)
		if err != nil || h.revives.Load() != 1 || !strings.Contains(out, "evs sandbox wait sbx_123") {
			t.Fatalf("%s: %q, %v", verb, out, err)
		}
	}
	h := &startupHandler{duplicate: true}
	cmd := startupCommand(t, h, "start", "fair-hawk")
	_, err := terminalOutput(t, cmd)
	if err == nil || !strings.Contains(err.Error(), "sbx_123, sbx_456") || h.revives.Load() != 0 {
		t.Fatalf("ambiguous start: %v", err)
	}
}

func TestSSHStoppedBeforeSigning(t *testing.T) {
	for _, args := range [][]string{{"ssh", "sbx_123"}, {"shell", "sbx_123", "--direct-ssh"}} {
		h := &startupHandler{states: []string{"stopped"}}
		cmd := startupCommand(t, h, args...)
		out, err := terminalOutput(t, cmd)
		if err == nil || !strings.Contains(err.Error(), "stopped") || !strings.Contains(out, "evs sandbox start sbx_123") || strings.Contains(out, "Everstack Sandbox") {
			t.Fatalf("%q, %v", out, err)
		}
	}
}
