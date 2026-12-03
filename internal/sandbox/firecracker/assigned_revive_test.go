package firecracker

import (
	"context"
	"encoding/json"
	"github.com/everstacklabs/everstack/internal/sandbox/logbuffer"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/toolbox"
)

func TestAssignedReviveReceiptSurvivesRetryAndRunnerRestart(t *testing.T) {
	// Keep the Unix socket path under Darwin's sockaddr_un limit.
	dir, err := os.MkdirTemp("/tmp", "evs-wake-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "vsock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var writes, extracts atomic.Int32
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(time.Second))
				if _, err := readLineUnbuffered(conn, 64); err != nil {
					t.Error(err)
					return
				}
				io.WriteString(conn, "OK 1024\n")
				var req rpcRequest
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				switch req.Method {
				case toolbox.MethodPing, toolbox.MethodSessionList:
				// Recovery probes the surviving guest.
				case toolbox.MethodWriteFile:
					writes.Add(1)
				case toolbox.MethodExec:
					extracts.Add(1)
				default:
					t.Errorf("unexpected guest method %s", req.Method)
				}
				io.WriteString(conn, `{"result":{"exit_code":0}}`)
			}()
		}
	}()
	defer func() { ln.Close(); wg.Wait() }()
	cfg := sandbox.InstanceConfig{TenantID: "t", SessionID: "s", AllocationID: "run-1", CPULimit: 1, MemoryMB: 1024}
	root := t.TempDir()
	workDir := filepath.Join(root, "warm-slot")
	if err := os.Mkdir(workDir, 0700); err != nil {
		t.Fatal(err)
	}
	process := exec.Command("sleep", "60")
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = process.Process.Kill(); _ = process.Wait() }()
	vm := &MicroVM{ID: "sbx", Config: cfg, workDir: workDir, Process: process.Process, VsockPath: socket, Vsock: NewVsockClient(42, socket), Status: sandbox.StatusRunning}
	b := &FirecrackerBackend{vms: map[string]*MicroVM{"sbx": vm}}
	ctx := context.Background()
	pending, token, err := b.CheckAssignedRevive(ctx, "sbx", cfg)
	if err != nil || pending == nil || !pending.BillingStartedAt.IsZero() {
		t.Fatalf("before restore: %+v %v", pending, err)
	}
	times := make(chan time.Time, 2)
	for i := 0; i < 2; i++ {
		go func() {
			inst, err := b.ReviveAssigned(ctx, "sbx", cfg, token, []byte("saved"))
			if err != nil {
				t.Error(err)
				times <- time.Time{}
				return
			}
			times <- inst.BillingStartedAt
		}()
	}
	first, second := <-times, <-times
	if first.IsZero() || !first.Equal(second) || writes.Load() != 1 || extracts.Load() != 1 {
		t.Fatalf("readiness %s/%s; guest writes %d extractions %d", first, second, writes.Load(), extracts.Load())
	}
	restarted := &FirecrackerBackend{config: FirecrackerConfig{WorkDir: root}, pool: &VMPool{}, vms: map[string]*MicroVM{}, logs: map[string]*logbuffer.Buffer{}}
	if err := restarted.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := restarted.TrackedIDs()["warm-slot"]; !ok || restarted.pool.active != 1 {
		t.Fatalf("warm allocation tracking after restart: %v, active %d", restarted.TrackedIDs(), restarted.pool.active)
	}
	got, newToken, err := restarted.CheckAssignedRevive(ctx, "sbx", cfg)
	if err != nil || got == nil || !got.BillingStartedAt.Equal(first) || got.Config.MemoryMB != 1024 || token == newToken {
		t.Fatalf("recovered receipt: %+v %v", got, err)
	}
	if _, err := restarted.ReviveAssigned(ctx, "sbx", cfg, newToken, []byte("changed")); err == nil {
		t.Fatal("accepted changed archive")
	}
	stale := cfg
	stale.AllocationID = "previous-run"
	if _, _, err := restarted.CheckAssignedRevive(ctx, "sbx", stale); err == nil {
		t.Fatal("read another allocation's receipt")
	}
	empty := &FirecrackerBackend{}
	_, permit, err := empty.CheckAssignedRevive(ctx, "sbx", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := empty.Destroy(ctx, "sbx"); err != nil {
		t.Fatal(err)
	}
	if _, err := empty.ReviveAssigned(ctx, "sbx", cfg, permit, nil); err == nil {
		t.Fatal("delayed stream recreated a destroyed allocation")
	}
}

func TestRecoveredAndBootingVMsSharePoolCapacity(t *testing.T) {
	cfg := DefaultFirecrackerConfig()
	cfg.Pool.MaxTotal, cfg.Pool.MaxSize, cfg.Pool.MinSize = 2, 2, 2
	p := newVMPool(cfg)
	p.active = 1 // One reattached allocation.
	if !p.reserveWarmSlot() || p.reserveWarmSlot() {
		t.Fatal("incorrect remaining capacity after recovery")
	}
	if _, err := p.Acquire(context.Background(), "cold", sandbox.InstanceConfig{NetworkMode: sandbox.NetworkDeny}); err == nil || !strings.Contains(err.Error(), "pool exhausted") {
		t.Fatalf("cold boot claimed a reserved slot: %v", err)
	}
	if _, err := p.acquireFromRootfs(context.Background(), "checkpoint-child", sandbox.InstanceConfig{}, "frozen-rootfs"); err == nil || !strings.Contains(err.Error(), "pool exhausted") {
		t.Fatalf("checkpoint restore claimed a reserved slot: %v", err)
	}
	p.warming--
	p.warm = append(p.warm, &MicroVM{ID: "warm", Network: &NetworkConfig{}})
	vm, err := p.Acquire(context.Background(), "assigned", sandbox.InstanceConfig{NetworkMode: sandbox.NetworkAllow})
	if err != nil || vm.ID != "assigned" || p.active != 2 || len(p.warm) != 0 {
		t.Fatalf("full pool could not assign its warm VM: %v", err)
	}
}

func TestAssignedReviveRestoresSnapshotAtOriginalPath(t *testing.T) {
	source := t.TempDir()
	dest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(source, "workspace", "workspace"), 0700); err != nil {
		t.Fatal(err)
	}
	files := []string{".marker", "workspace/nested"}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(source, "workspace", name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(t.TempDir(), "workspace.tar.gz")
	if out, err := exec.Command("tar", "-czf", archive, "-C", source, "workspace").CombinedOutput(); err != nil {
		t.Fatalf("snapshot: %s: %v", out, err)
	}
	command := extractWorkspaceCommand(archive, dest)
	if out, err := exec.Command(command[0], command[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("restore: %s: %v", out, err)
	}
	for _, name := range files {
		b, err := os.ReadFile(filepath.Join(dest, name))
		if err != nil || string(b) != name {
			t.Fatalf("restored %s: %q, %v", name, b, err)
		}
	}
}
