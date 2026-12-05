package firecracker

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// The receipt lives beside state.json on the runner, outside the guest.
type workspaceReceipt struct {
	AllocationID string
	Digest       [sha256.Size]byte
	ReadyAt      time.Time
}

func readWorkspaceReceipt(vm *MicroVM) (workspaceReceipt, error) {
	var receipt workspaceReceipt
	if vm.workDir == "" {
		return receipt, errors.New("VM has no state directory")
	}
	data, err := os.ReadFile(filepath.Join(vm.workDir, "workspace-ready.json"))
	if errors.Is(err, os.ErrNotExist) {
		return receipt, nil
	}
	if err != nil {
		return receipt, err
	}
	if err := json.Unmarshal(data, &receipt); err != nil {
		return receipt, err
	}
	if receipt.AllocationID != vm.Config.AllocationID || receipt.ReadyAt.IsZero() {
		return receipt, errors.New("workspace receipt does not match allocation")
	}
	return receipt, nil
}

func writeWorkspaceReceipt(vm *MicroVM, receipt workspaceReceipt) error {
	path := filepath.Join(vm.workDir, "workspace-ready.json")
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(vm.workDir, ".workspace-ready-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(vm.workDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (b *FirecrackerBackend) assignedVM(id string, cfg sandbox.InstanceConfig) (*MicroVM, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	vm := b.vms[id]
	if cfg.AllocationID == "" || cfg.TenantID == "" || cfg.SessionID == "" {
		return nil, errors.New("missing allocation identity")
	}
	if vm != nil && (vm.Config.AllocationID != cfg.AllocationID || vm.Config.TenantID != cfg.TenantID || vm.Config.SessionID != cfg.SessionID || (cfg.OwnerRunID != "" && vm.Config.OwnerRunID != cfg.OwnerRunID)) {
		return nil, errors.New("sandbox has a different allocation")
	}
	return vm, nil
}

// CheckAssignedRevive lets a new gateway recover readiness even if the source
// archive is subsequently unavailable. A live VM without a receipt is pending.
func (b *FirecrackerBackend) CheckAssignedRevive(ctx context.Context, id string, cfg sandbox.InstanceConfig) (*sandbox.Instance, string, error) {
	lock := b.allocationLock(id)
	lock.Lock()
	defer lock.Unlock()
	vm, err := b.assignedVM(id, cfg)
	if err != nil {
		return nil, "", err
	}
	// An absence observation supersedes any stream still in flight for
	// that slot. A stale upload cannot boot after the gateway parked a wake.
	if vm == nil || lock.probeToken == "" {
		lock.probeToken = rand.Text()
	}
	if vm == nil {
		return nil, lock.probeToken, nil
	}
	receipt, err := readWorkspaceReceipt(vm)
	if err != nil {
		return nil, lock.probeToken, err
	}
	inst, err := b.Status(ctx, id)
	if err == nil {
		inst.Config = vm.Config
		inst.BillingStartedAt = receipt.ReadyAt
	}
	return inst, lock.probeToken, err
}

// The snapshot RPC archives /workspace from the guest root.
func extractWorkspaceCommand(archivePath, workspaceDir string) []string {
	return []string{"sh", "-c", `tar -xzf "$1" -C "$2" --strip-components=1 --no-same-owner --no-same-permissions && rm -f "$1"`, "restore-workspace", archivePath, workspaceDir}
}

func (b *FirecrackerBackend) ReviveAssigned(ctx context.Context, id string, cfg sandbox.InstanceConfig, token string, archive []byte) (*sandbox.Instance, error) {
	lock := b.allocationLock(id)
	lock.Lock()
	defer lock.Unlock()
	if token == "" || token != lock.probeToken {
		return nil, errors.New("revive probe expired")
	}
	if _, err := b.assignedVM(id, cfg); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	inst, err := b.create(ctx, id, cfg, "")
	if err != nil {
		return nil, err
	}
	vm, err := b.assignedVM(id, cfg)
	if err != nil || vm == nil {
		return nil, errors.New("revive allocation disappeared")
	}
	receipt, err := readWorkspaceReceipt(vm)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(archive)
	if !receipt.ReadyAt.IsZero() {
		if receipt.Digest != digest {
			return nil, errors.New("workspace content changed for this allocation")
		}
		inst.BillingStartedAt = receipt.ReadyAt
		return inst, nil
	}
	if len(archive) != 0 {
		if err := vm.ToolboxWriteFile(ctx, "/tmp/everstack_restore.tar.gz", archive); err != nil {
			return nil, err
		}
		res, err := vm.ToolboxExec(ctx, ExecCommand{
			ID: "restore-" + cfg.AllocationID, TimeoutMS: 90000,
			Command: extractWorkspaceCommand("/tmp/everstack_restore.tar.gz", "/workspace"),
		})
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, fmt.Errorf("guest workspace extraction exited %d", res.ExitCode)
		}
	}
	inst.BillingStartedAt = time.Now().UTC()
	err = writeWorkspaceReceipt(vm, workspaceReceipt{AllocationID: cfg.AllocationID, Digest: digest, ReadyAt: inst.BillingStartedAt})
	if err != nil {
		return nil, err
	}
	return inst, nil
}
