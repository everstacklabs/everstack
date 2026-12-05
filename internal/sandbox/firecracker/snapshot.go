package firecracker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	"github.com/google/uuid"
)

// SnapshotTrigger labels why a snapshot was taken so the manifest /
// metrics can distinguish user-initiated sleep from background
// periodic snapshots.
type SnapshotTrigger string

const (
	TriggerSleep    SnapshotTrigger = "sleep"
	TriggerPeriodic SnapshotTrigger = "periodic"
	TriggerShutdown SnapshotTrigger = "shutdown"
)

// SaveSnapshot pauses the VM, captures state, memory and an immutable root
// disk, resumes the VM, then uploads only those captured files. On error it is best-effort
// resumed so a failed snapshot doesn't leave a running sandbox stuck
// in the Paused state.
//
// The function is safe to call against a paused VM (Pause is
// idempotent at the Firecracker API level for "already paused" only
// in newer versions — we treat the error as fatal so callers don't
// silently snapshot a VM whose state they didn't intend to change).
func SaveSnapshot(ctx context.Context, vm *MicroVM, tenantID, agentID string, store snapshot.Store, trigger SnapshotTrigger) (*snapshot.Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if vm == nil {
		return nil, errors.New("firecracker.SaveSnapshot: nil vm")
	}
	if store == nil {
		return nil, errors.New("firecracker.SaveSnapshot: nil store")
	}
	if tenantID == "" {
		return nil, errors.New("firecracker.SaveSnapshot: tenantID required")
	}

	if vm.Config.TenantID != tenantID {
		return nil, errors.New("firecracker.SaveSnapshot: tenant ownership mismatch")
	}
	if _, disabled := store.(*snapshot.Disabled); disabled {
		return nil, errors.New("firecracker.SaveSnapshot: snapshot storage disabled")
	}
	if err := vm.lockOperation(ctx); err != nil {
		return nil, err
	}
	defer vm.operationMu.Unlock()
	if vm.Lifecycle.Load() == LifecycleTerminating || vm.Lifecycle.Load() == LifecycleTerminated {
		return nil, errors.New("firecracker.SaveSnapshot: VM is terminating")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Stat(vm.RootfsPath)
	if err != nil {
		return nil, err
	}
	release, err := reserveCheckpointDisk(filepath.Dir(vm.workDir), info.Size()+max(0, vm.MemoryMB)*(1<<20)+(1<<20), 0)
	if err != nil {
		return nil, err
	}
	defer release()
	client := newVMAPIClient(vm.SocketPath)

	// Stage local file paths inside the VM's workdir so cleanup is
	// scoped and snapshots from one VM never collide with another.
	stage, err := os.MkdirTemp(vm.workDir, "capture-")
	if err != nil {
		return nil, fmt.Errorf("firecracker.SaveSnapshot: stage dir: %w", err)
	}
	defer os.RemoveAll(stage)
	statePath := filepath.Join(stage, "state.fcsnap")
	memPath := filepath.Join(stage, "memory.bin")

	// Pause + snapshot + resume must form one logical operation. If
	// we fail to resume after a successful snapshot, the VM stays
	// paused and the next request to it will hang. Always attempt
	// resume in a deferred path.
	pauseCtx, pauseCancel := context.WithTimeout(ctx, 5*time.Second)
	defer pauseCancel()
	if err := client.Pause(pauseCtx); err != nil {
		return nil, fmt.Errorf("firecracker.SaveSnapshot: pause: %w", err)
	}
	resumed := false
	defer func() {
		if resumed {
			return
		}
		resumeCtx, resumeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer resumeCancel()
		if err := client.Resume(resumeCtx); err != nil {
			logger.WithFields("vm_id", vm.ID, "error", err.Error()).
				Error("firecracker.SaveSnapshot: failed to resume after snapshot error; VM may be stuck paused")
		}
	}()

	createCtx, createCancel := context.WithTimeout(ctx, 2*time.Minute)
	defer createCancel()
	if err := client.CreateSnapshot(createCtx, statePath, memPath, SnapshotTypeFull); err != nil {
		return nil, fmt.Errorf("firecracker.SaveSnapshot: create: %w", err)
	}

	// Freeze the disk while the CPUs remain paused. Uploading the live
	// rootfs after resume mixes old RAM with newer filesystem contents.
	rootfsPath := filepath.Join(stage, "rootfs.ext4")
	if err := freezeRootfs(ctx, vm.RootfsPath, rootfsPath, false); err != nil {
		return nil, fmt.Errorf("firecracker.SaveSnapshot: freeze disk: %w", err)
	}
	capturedAt := time.Now().UTC()

	resumeCtx, resumeCancel := context.WithTimeout(ctx, 5*time.Second)
	if err := client.Resume(resumeCtx); err != nil {
		resumeCancel()
		return nil, fmt.Errorf("firecracker.SaveSnapshot: resume: %w", err)
	}
	resumeCancel()
	resumed = true

	manifest := &snapshot.Manifest{
		Version:    2,
		Generation: uuid.NewString(),
		VCPUs:      vm.VCPUs,
		MemoryMB:   vm.MemoryMB,
		SandboxID:  vm.ID,
		TenantID:   tenantID,
		AgentID:    agentID,
		Backend:    "firecracker",
		TakenAt:    capturedAt,
		Trigger:    string(trigger),
	}
	published := false
	defer func() {
		if !published {
			if cleaner, ok := store.(interface {
				DiscardUnpublished(context.Context, *snapshot.Manifest) error
			}); ok {
				cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				_ = cleaner.DiscardUnpublished(cleanup, manifest)
			}
		}
	}()
	// Capture network identity so the restore path can patch the
	// firecracker config with a matching guest MAC + iface_id before
	// load_snapshot. Without this the restored VM either boots with a
	// different MAC (guest kernel sees an interface flap) or no host-
	// side TAP attached at all.
	if vm.Network != nil {
		// DNSServers is deliberately left empty. The guest's resolver is
		// its own TAP host IP, which is not an upstream and means nothing
		// on another host; restore takes DNS upstreams from the operator
		// and the egress policy from the sandbox record.
		manifest.Network = &snapshot.NetworkSpec{
			IfaceID:  "eth0",
			GuestMAC: vm.Network.GuestMAC,
			GuestIP:  vm.Network.GuestIP,
			HostIP:   vm.Network.HostIP,
			MTU:      vm.Network.MTU,
		}
	}

	// Stream each kind to the store as a file reader so we never
	// buffer multi-GB rootfs in memory.
	for _, item := range []struct {
		kind        snapshot.Kind
		localPath   string
		contentType string
	}{
		{snapshot.KindState, statePath, "application/octet-stream"},
		{snapshot.KindMemory, memPath, "application/octet-stream"},
		{snapshot.KindRootfs, rootfsPath, "application/octet-stream"},
	} {
		rec, err := streamFileToStore(ctx, store, tenantID, vm.ID, item.kind, item.contentType, item.localPath)
		if err != nil {
			return nil, fmt.Errorf("firecracker.SaveSnapshot: upload %s: %w", item.kind, err)
		}
		manifest.Streams = append(manifest.Streams, rec)
	}

	if err := store.PutManifest(ctx, *manifest); err != nil {
		return nil, fmt.Errorf("firecracker.SaveSnapshot: manifest: %w", err)
	}
	published = true

	// Snapshot files are reproducible from R2 now — drop the local
	// copies so we don't bloat the host. Keep rootfs (vm.RootfsPath)
	// alone: it's the VM's live disk, not a snapshot artifact.
	_ = os.Remove(statePath)
	_ = os.Remove(memPath)

	logger.WithFields(
		"vm_id", vm.ID,
		"tenant_id", tenantID,
		"trigger", string(trigger),
		"streams", len(manifest.Streams),
	).Info("firecracker.SaveSnapshot: complete")
	return manifest, nil
}

func streamFileToStore(ctx context.Context, store snapshot.Store, tenantID, sandboxID string, kind snapshot.Kind, contentType, localPath string) (snapshot.StreamRecord, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return snapshot.StreamRecord{}, fmt.Errorf("open %s: %w", localPath, err)
	}
	defer f.Close()
	rec, err := store.PutStream(ctx, tenantID, sandboxID, kind, contentType, f)
	if err != nil {
		return snapshot.StreamRecord{}, err
	}
	return rec, nil
}
