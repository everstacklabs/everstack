package firecracker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

var filesystemTransferSlots = make(chan struct{}, 2)

func (b *FirecrackerBackend) filesystemStage(ctx context.Context) (string, func(), error) {
	select {
	case filesystemTransferSlots <- struct{}{}:
	case <-ctx.Done():
		return "", nil, ctx.Err()
	}
	release := func() { <-filesystemTransferSlots }
	// Outside both the VM workdir reaper and the base-image GC namespaces.
	root := filepath.Join(filepath.Dir(b.config.WorkDir), "checkpoint-staging")
	if err := os.MkdirAll(root, 0700); err != nil {
		release()
		return "", nil, err
	}
	// Transfers have a four-minute deadline. Reclaim crash leftovers only
	// after a full day, without following links or entering other namespaces.
	if entries, err := os.ReadDir(root); err == nil {
		for _, entry := range entries {
			if entry.IsDir() && strings.HasPrefix(entry.Name(), "transfer-") {
				if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
					_ = os.RemoveAll(filepath.Join(root, entry.Name()))
				}
			}
		}
	}
	dir, err := os.MkdirTemp(root, "transfer-")
	if err != nil {
		release()
		return "", nil, err
	}
	return dir, func() { os.RemoveAll(dir); release() }, nil
}

func (b *FirecrackerBackend) ExportFilesystem(ctx context.Context, id, tenantID, runID string, maxBytes int64, dest io.Writer) error {
	if tenantID == "" || runID == "" || maxBytes <= 0 || maxBytes > 1<<40 {
		return errors.New("invalid filesystem export ownership or limit")
	}
	b.mu.RLock()
	vm := b.vms[id]
	b.mu.RUnlock()
	if vm == nil || vm.Config.TenantID != tenantID || vm.Config.OwnerRunID != runID {
		return errors.New("filesystem export source not found")
	}
	info, err := os.Stat(vm.RootfsPath)
	if err != nil {
		return err
	}
	release, err := reserveCheckpointDisk(b.config.WorkDir, info.Size(), b.config.MinFreeDiskMB)
	if err != nil {
		return err
	}
	defer release()
	stage, cleanup, err := b.filesystemStage(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	if err := checkDiskHeadroom(b.config.WorkDir, b.config.MinFreeDiskMB); err != nil {
		return err
	}
	path := filepath.Join(stage, "rootfs.ext4")
	err = func() error {
		if err := vm.lockOperation(ctx); err != nil {
			return err
		}
		defer vm.operationMu.Unlock()
		if vm.Lifecycle.Load() == LifecycleTerminating || vm.Lifecycle.Load() == LifecycleTerminated {
			return errors.New("filesystem export source is terminating")
		}
		info, err := os.Stat(vm.RootfsPath)
		if err != nil {
			return err
		}
		if info.Size() > maxBytes {
			return errors.New("filesystem export exceeds scan reservation")
		}
		return captureFilesystem(ctx, vm, path, false)
	}()
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.CopyBuffer(dest, &captureReader{ctx: ctx, Reader: f}, make([]byte, 1<<20))
	return err
}

func (b *FirecrackerBackend) ImportFilesystem(ctx context.Context, id string, cfg sandbox.InstanceConfig, size int64, sum string, source io.Reader) (*sandbox.Instance, error) {
	if err := validateVMID(id); err != nil {
		return nil, err
	}
	decoded, err := hex.DecodeString(sum)
	if err != nil || len(decoded) != sha256.Size || size <= 0 || size > 1<<40 || cfg.DiskMB <= 0 || size > cfg.DiskMB*(1<<20) {
		return nil, errors.New("invalid filesystem import size or digest")
	}
	if cfg.TenantID == "" || cfg.OwnerRunID == "" || cfg.ProvisioningOperationID == "" || cfg.NetworkMode != sandbox.NetworkDeny || len(cfg.EnvVars) > 0 || cfg.SSHEnabled || cfg.AgentID != "" || cfg.RepoHostPath != "" {
		return nil, errors.New("filesystem import requires fresh quarantined identity")
	}
	release, err := reserveCheckpointDisk(b.config.WorkDir, 2*size, b.config.MinFreeDiskMB)
	if err != nil {
		return nil, err
	}
	defer release()
	stage, cleanup, err := b.filesystemStage(ctx)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if err := checkDiskHeadroom(b.config.WorkDir, b.config.MinFreeDiskMB); err != nil {
		return nil, err
	}
	path := filepath.Join(stage, "rootfs.ext4")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(f, h), io.LimitReader(&captureReader{ctx: ctx, Reader: source}, size+1), make([]byte, 1<<20))
	if err != nil {
		return nil, err
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != sum {
		return nil, errors.New("filesystem import integrity check failed")
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return b.create(ctx, id, cfg, path)
}
