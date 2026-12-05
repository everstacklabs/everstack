package firecracker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/logbuffer"
)

func forkHarness(t *testing.T) (*FirecrackerBackend, *MicroVM, sandbox.InstanceConfig) {
	t.Helper()
	parent, _ := captureVM(t)
	parent.Config.OwnerRunID = "parent-run"
	parent.Config.EnvVars = map[string]string{"SECRET": "parent-only"}
	dir := t.TempDir()
	b := &FirecrackerBackend{config: FirecrackerConfig{WorkDir: dir}, vms: map[string]*MicroVM{parent.ID: parent}, logs: map[string]*logbuffer.Buffer{}}
	b.pool = &VMPool{
		config: FirecrackerConfig{WorkDir: dir, Pool: VMPoolConfig{MaxTotal: 2}},
		active: 1,
	}
	oldFlush, oldCreate := flushFilesystemFn, createVMFromRootfsFn
	t.Cleanup(func() { flushFilesystemFn = oldFlush; createVMFromRootfsFn = oldCreate })
	flushFilesystemFn = func(context.Context, *MicroVM) error { return nil }
	createVMFromRootfsFn = func(_ context.Context, cfg FirecrackerConfig, id string, ic sandbox.InstanceConfig, frozen string) (*MicroVM, error) {
		childDir := filepath.Join(cfg.WorkDir, id)
		if err := os.Mkdir(childDir, 0700); err != nil {
			return nil, err
		}
		root := filepath.Join(childDir, "rootfs.ext4")
		if _, err := cloneRootfs(frozen, root); err != nil {
			return nil, err
		}
		return &MicroVM{ID: id, RootfsPath: root, workDir: childDir, Config: ic, Status: sandbox.StatusRunning, CreatedAt: time.Now()}, nil
	}
	cfg := sandbox.InstanceConfig{TenantID: "tenant", OwnerRunID: "child-run", ProvisioningOperationID: "operation", NetworkMode: sandbox.NetworkDeny, SessionID: "child"}
	return b, parent, cfg
}

func TestFilesystemForkIndependentDiskAndIdempotentChild(t *testing.T) {
	b, parent, cfg := forkHarness(t)
	child, err := b.ForkFilesystem(context.Background(), parent.ID, "parent-run", "child", cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	vm := b.vms[child.ID]
	data, err := os.ReadFile(vm.RootfsPath)
	if err != nil || string(data) != "captured disk" {
		t.Fatalf("files were not preserved: %q %v", data, err)
	}
	if child.Config.OwnerRunID == parent.Config.OwnerRunID || len(child.Config.EnvVars) != 0 || child.Config.NetworkMode != sandbox.NetworkDeny {
		t.Fatal("child inherited parent authority")
	}
	if err := os.WriteFile(vm.RootfsPath, []byte("child write"), 0600); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(parent.RootfsPath)
	if string(data) != "new live disk" {
		t.Fatal("child changed parent's disk")
	}
	delete(b.vms, parent.ID)
	os.RemoveAll(parent.workDir)
	if _, err := b.ForkFilesystem(context.Background(), parent.ID, "parent-run", "child", cfg, false); err != nil {
		t.Fatalf("retry lost existing child: %v", err)
	}
	data, _ = os.ReadFile(vm.RootfsPath)
	if string(data) != "child write" {
		t.Fatal("retry or parent deletion replaced child disk")
	}
	if b.pool.active != 2 {
		t.Fatalf("duplicate reservation: %d", b.pool.active)
	}
	cfg.ProvisioningOperationID = "other-operation"
	if _, err := b.ForkFilesystem(context.Background(), parent.ID, "parent-run", "child", cfg, false); err == nil {
		t.Fatal("accepted operation collision")
	}
}

func TestFilesystemForkRejectsForeignTenantAndStaleRun(t *testing.T) {
	for _, tc := range []struct{ name, tenant, run string }{{"foreign tenant", "victim", "parent-run"}, {"stale run", "tenant", "old-run"}} {
		t.Run(tc.name, func(t *testing.T) {
			b, parent, cfg := forkHarness(t)
			cfg.TenantID = tc.tenant
			if _, err := b.ForkFilesystem(context.Background(), parent.ID, tc.run, "child", cfg, false); err == nil {
				t.Fatal("fork crossed ownership boundary")
			}
			if b.pool.active != 1 {
				t.Fatal("rejected fork reserved compute")
			}
		})
	}
}

func TestFilesystemForkRequiresQuarantine(t *testing.T) {
	b, parent, cfg := forkHarness(t)
	cfg.NetworkMode = sandbox.NetworkAllow
	if _, err := b.ForkFilesystem(context.Background(), parent.ID, "parent-run", "child", cfg, false); err == nil {
		t.Fatal("fork bypassed quarantine")
	}
	cfg.NetworkMode = sandbox.NetworkDeny
	cfg.EnvVars = map[string]string{"SANDBOX_MOUNTS_JSON": "sensitive mount"}
	if _, err := b.ForkFilesystem(context.Background(), parent.ID, "parent-run", "child", cfg, false); err == nil {
		t.Fatal("fork inherited mount authority")
	}
}

func TestStatusReportsRecoverySourceIdentity(t *testing.T) {
	b, parent, _ := forkHarness(t)
	inst, err := b.Status(context.Background(), parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Config.OwnerRunID != "parent-run" || inst.Config.TenantID != "tenant" || len(inst.Config.EnvVars) != 0 {
		t.Fatal("status must report the source identity without injected environment")
	}
}

func TestForkIdentityRequiresAssignedMachineID(t *testing.T) {
	const assigned = "83e74e808c8b4d748fedd7a9ce02f85e"
	for _, tc := range []struct {
		name     string
		reported string
		wantErr  bool
	}{
		{"assigned", assigned + "\n", false},
		{"inherited", "61418752cac843fd8adfb6a591915718\n", true},
		{"missing", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guest := &fakeGuest{execResult: &sandbox.ExecResult{Stdout: tc.reported}}
			err := initializeForkIdentity(t.Context(), guest, "child-token", assigned)
			if (err != nil) != tc.wantErr {
				t.Fatalf("initializeForkIdentity returned %v", err)
			}
		})
	}
}
