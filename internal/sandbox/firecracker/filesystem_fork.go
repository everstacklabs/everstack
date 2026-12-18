package firecracker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

// The child stays quarantined until the guest reports the identity assigned at boot.
func initializeForkIdentity(ctx context.Context, guest guestAgentClient, token, machineID string) error {
	if err := guest.SetAgentToken(ctx, token); err != nil {
		return fmt.Errorf("rotate fork guest authority: %w", err)
	}
	result, err := guest.Exec(ctx, ExecCommand{Command: []string{"sh", "-ec", `rm -f /var/lib/systemd/random-seed /etc/ssh/ssh_host_*
if command -v pkill >/dev/null 2>&1; then pkill -x sshd || true; fi
cat /etc/machine-id`}, TimeoutMS: 10000})
	if err != nil {
		return fmt.Errorf("initialize fork guest identity: %w", err)
	}
	if result == nil || result.TimedOut || result.ExitCode != 0 {
		return errors.New("reset fork guest identity failed")
	}
	if machineID == "" || strings.TrimSpace(result.Stdout) != machineID {
		return errors.New("fork guest machine ID differs from assigned identity")
	}
	return nil
}

func validateVMID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\\x00\r\n") || strings.TrimSpace(id) != id {
		return errors.New("invalid sandbox ID")
	}
	return nil
}

// ForkFilesystem copies the whole root disk, including installed tools. It
// cold-boots a separate VM; process memory and external mounts are not copied.
// Quarantine is mandatory for this first capability. Public admission chooses
// the child ID, run and operation, and enforces compute/storage reservations.
func (b *FirecrackerBackend) ForkFilesystem(ctx context.Context, sourceID, sourceRunID, id string, cfg sandbox.InstanceConfig, requireReflink bool) (*sandbox.Instance, error) {
	if sourceID == id || cfg.TenantID == "" || cfg.OwnerRunID == "" || cfg.ProvisioningOperationID == "" || sourceRunID == "" {
		return nil, errors.New("fork requires distinct identities and operation ownership")
	}
	if cfg.NetworkMode != sandbox.NetworkDeny || len(cfg.EnvVars) > 0 || cfg.AgentID != "" || cfg.SSHEnabled || cfg.RepoHostPath != "" {
		return nil, errors.New("filesystem forks require quarantine and fresh authority")
	}
	if err := validateVMID(id); err != nil {
		return nil, err
	}
	b.mu.RLock()
	existing := b.vms[id]
	b.mu.RUnlock()
	if existing != nil {
		return b.create(ctx, id, cfg, "")
	}
	b.mu.RLock()
	parent := b.vms[sourceID]
	b.mu.RUnlock()
	if parent == nil || parent.Config.TenantID != cfg.TenantID || parent.Config.OwnerRunID != sourceRunID {
		return nil, errors.New("fork source not found in this tenant and run")
	}
	if err := parent.lockOperation(ctx); err != nil {
		return nil, err
	}
	defer parent.operationMu.Unlock()
	if parent.Lifecycle.Load() == LifecycleTerminated || parent.Lifecycle.Load() == LifecycleTerminating {
		return nil, errors.New("fork source is terminating")
	}
	info, err := os.Stat(parent.RootfsPath)
	if err != nil {
		return nil, err
	}
	release, err := reserveCheckpointDisk(b.config.WorkDir, 2*info.Size(), b.config.MinFreeDiskMB)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := checkDiskHeadroom(b.config.WorkDir, b.config.MinFreeDiskMB); err != nil {
		return nil, err
	}
	frozen, err := os.CreateTemp(parent.workDir, "fork-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(frozen.Name())
	defer frozen.Close()
	if err := captureFilesystem(ctx, parent, frozen, requireReflink); err != nil {
		return nil, err
	}
	return b.create(ctx, id, cfg, frozen.Name())
}

// captureFilesystem flushes guest writes before pausing. The result is a
// crash-consistent filesystem image; application transaction consistency
// still requires the caller's quiesce hook.
func captureFilesystem(ctx context.Context, vm *MicroVM, dest *os.File, requireReflink bool) error {
	if err := flushFilesystemFn(ctx, vm); err != nil {
		return err
	}
	client := newVMAPIClient(vm.SocketPath)
	pauseCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err := client.Pause(pauseCtx)
	cancel()
	if err != nil {
		return err
	}
	resumed := false
	defer func() {
		if !resumed {
			resumeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = client.Resume(resumeCtx)
		}
	}()
	if err := freezeRootfsToFile(ctx, vm.RootfsPath, dest, requireReflink); err != nil {
		return err
	}
	resumeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = client.Resume(resumeCtx)
	cancel()
	resumed = err == nil
	return err
}

func freezeRootfs(ctx context.Context, source, dest string, requireReflink bool) error {
	dst, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dst.Close()
	if err := freezeRootfsToFile(ctx, source, dst, requireReflink); err != nil {
		os.Remove(dest)
		return err
	}
	return nil
}

func freezeRootfsToFile(ctx context.Context, source string, dst *os.File, requireReflink bool) error {
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := ficlone(src, dst); err != nil {
		if requireReflink || !isReflinkUnsupported(err) {
			return fmt.Errorf("reflink capture unavailable: %w", err)
		}
		if _, err := io.CopyBuffer(dst, &captureReader{ctx: ctx, Reader: src}, make([]byte, 1<<20)); err != nil {
			return err
		}
	}
	return dst.Sync()
}

type captureReader struct {
	io.Reader
	ctx context.Context
}

func (r *captureReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func (p *VMPool) acquireFromRootfs(ctx context.Context, id string, cfg sandbox.InstanceConfig, rootfs string) (*MicroVM, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	reserved := p.footprintMB(cfg.MemoryMB)
	p.mu.Lock()
	if err := p.admitLocked(reserved); err != nil {
		p.mu.Unlock()
		return nil, err
	}
	p.mu.Unlock()
	vm, err := createVMFromRootfsFn(ctx, p.config, id, cfg, rootfs)
	if err != nil {
		p.mu.Lock()
		p.releaseLocked(reserved)
		p.mu.Unlock()
		return nil, err
	}
	vm.poolMemMB = reserved
	return vm, nil
}

var createVMFromRootfsFn = createVMFromRootfs

var flushFilesystemFn = func(ctx context.Context, vm *MicroVM) error {
	result, err := vm.ToolboxExec(ctx, ExecCommand{Command: []string{"sync"}, TimeoutMS: 10000})
	if err != nil {
		return fmt.Errorf("flush filesystem: %w", err)
	}
	if result == nil || result.ExitCode != 0 {
		return errors.New("flush filesystem failed")
	}
	return nil
}

func (vm *MicroVM) lockOperation(ctx context.Context) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if vm.operationMu.TryLock() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
