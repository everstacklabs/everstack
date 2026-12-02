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

const transferFilePrefix = ".checkpoint-transfer-"

var filesystemTransferSlots = make(chan struct{}, 2)

func (b *FirecrackerBackend) filesystemStage(ctx context.Context) (*os.File, func(), error) {
	select {
	case filesystemTransferSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	release := func() { <-filesystemTransferSlots }
	// Use the volume charged by reserveCheckpointDisk. VM recovery and the
	// workdir reconciler scan directories, so they ignore these regular files.
	root := b.config.WorkDir
	if entries, err := os.ReadDir(root); err == nil {
		for _, entry := range entries {
			if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), transferFilePrefix) {
				if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
					_ = os.Remove(filepath.Join(root, entry.Name()))
				}
			}
		}
	}
	f, err := os.CreateTemp(root, transferFilePrefix)
	if err != nil {
		release()
		return nil, nil, err
	}
	return f, func() {
		f.Close()
		os.Remove(f.Name())
		release()
	}, nil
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
		return captureFilesystem(ctx, vm, stage, false)
	}()
	if err != nil {
		return err
	}
	if _, err := stage.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = io.CopyBuffer(dest, &captureReader{ctx: ctx, Reader: stage}, make([]byte, 1<<20))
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
	h := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(stage, h), io.LimitReader(&captureReader{ctx: ctx, Reader: source}, size+1), make([]byte, 1<<20))
	if err != nil {
		return nil, err
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != sum {
		return nil, errors.New("filesystem import integrity check failed")
	}
	if err := stage.Sync(); err != nil {
		return nil, err
	}
	return b.create(ctx, id, cfg, stage.Name())
}
