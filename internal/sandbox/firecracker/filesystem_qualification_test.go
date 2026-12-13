//go:build recoveryqualification

package firecracker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
)

// Both phases operate on synthetic data. The restore phase consumes only the
// exported disk and receipt after the source VM and local fork were destroyed.
type qualificationReceipt struct {
	HostBoot, GuestBoot, MachineID, Marker, SHA256 string
	Bytes                                          int64
}

func qualificationBackend(t *testing.T) (*FirecrackerBackend, string, string) {
	t.Helper()
	dir := os.Getenv("EVS_QUALIFICATION_DIR")
	if !filepath.IsAbs(dir) {
		t.Fatal("EVS_QUALIFICATION_DIR must be a disposable absolute directory")
	}
	cfg := DefaultFirecrackerConfig()
	cfg.BinaryPath = filepath.Join(dir, "firecracker")
	cfg.KernelPath = filepath.Join(dir, "vmlinux")
	cfg.RootfsDir = dir
	var err error
	cfg.WorkDir, err = os.MkdirTemp(dir, "vms-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(cfg.WorkDir) })
	cfg.Pool = VMPoolConfig{MaxTotal: 2}
	b, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.pool.Stop)
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	return b, dir, strings.TrimSpace(string(boot))
}

func qualificationExec(t *testing.T, b *FirecrackerBackend, id string, args ...string) string {
	t.Helper()
	result, err := b.Exec(t.Context(), id, sandbox.ExecRequest{Command: args, Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || result.TimedOut {
		t.Fatalf("guest command failed: %d %s", result.ExitCode, result.Stderr)
	}
	return strings.TrimSpace(result.Stdout)
}

func qualificationConfig(t *testing.T) sandbox.InstanceConfig {
	t.Helper()
	disk := int64(2048)
	if value := os.Getenv("EVS_QUALIFICATION_DISK_MB"); value != "" {
		var err error
		disk, err = strconv.ParseInt(value, 10, 64)
		if err != nil || disk < 2048 || disk > 32768 {
			t.Fatal("EVS_QUALIFICATION_DISK_MB must be between 2048 and 32768")
		}
	}
	return sandbox.InstanceConfig{TenantID: "qualification", SessionID: uuid.NewString(), OwnerRunID: uuid.NewString(), ProvisioningOperationID: uuid.NewString(), NetworkMode: sandbox.NetworkDeny, MemoryMB: 2048, CPULimit: 1, DiskMB: disk}
}

func checkQualificationGuest(t *testing.T, b *FirecrackerBackend, id string, receipt qualificationReceipt) {
	t.Helper()
	if marker := qualificationExec(t, b, id, "/usr/local/bin/evs-checkpoint-proof"); marker != receipt.Marker {
		t.Fatal("installed executable lost")
	}
	if marker := qualificationExec(t, b, id, "cat", "/workspace/proof"); marker != receipt.Marker {
		t.Fatal("workspace contents lost")
	}
	boot := qualificationExec(t, b, id, "cat", "/proc/sys/kernel/random/boot_id")
	machine := qualificationExec(t, b, id, "cat", "/etc/machine-id")
	if boot == "" || boot == receipt.GuestBoot {
		t.Fatal("child kernel boot ID was empty or inherited")
	}
	if machine == "" || machine == receipt.MachineID {
		t.Fatal("child machine ID was empty or inherited")
	}
	qualificationExec(t, b, id, "sh", "-ec", "test -z \"$(ls /sys/class/net | grep -vx lo)\"")
}

type qualificationBrokenUpload struct{ called bool }

func (w *qualificationBrokenUpload) Write([]byte) (int, error) {
	w.called = true
	return 0, io.ErrClosedPipe
}

func checkQualificationStageReleased(t *testing.T, b *FirecrackerBackend) {
	t.Helper()
	pending, err := filepath.Glob(filepath.Join(b.config.WorkDir, transferFilePrefix+"*"))
	if err != nil || len(pending) != 0 || len(filesystemTransferSlots) != 0 {
		t.Fatalf("left scratch or an occupied transfer slot after failure: %v %v", pending, err)
	}
}

func TestQualificationFilesystemSource(t *testing.T) {
	b, dir, host := qualificationBackend(t)
	cfg := qualificationConfig(t)
	started := time.Now()
	parent, err := b.Create(t.Context(), "proof-parent", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Destroy(context.Background(), parent.ID) })
	source, err := b.Status(t.Context(), parent.ID)
	if err != nil || source.Config.TenantID != cfg.TenantID || source.Config.OwnerRunID != cfg.OwnerRunID {
		t.Fatal("source ownership unavailable", err)
	}
	r := qualificationReceipt{HostBoot: host, Marker: uuid.NewString()}
	r.GuestBoot = qualificationExec(t, b, parent.ID, "cat", "/proc/sys/kernel/random/boot_id")
	t.Logf("source first command in %v", time.Since(started))
	r.MachineID = qualificationExec(t, b, parent.ID, "cat", "/etc/machine-id")
	if r.MachineID == "" || r.GuestBoot == "" {
		t.Fatal("source identity unavailable")
	}
	qualificationExec(t, b, parent.ID, "sh", "-ec", `mkdir -p /workspace
printf '%s\n' "$1" > /workspace/proof
printf '#!/bin/sh\nprintf "%%s\\n" "%s"\n' "$1" > /usr/local/bin/evs-checkpoint-proof
chmod 755 /usr/local/bin/evs-checkpoint-proof`, "sh", r.Marker)
	if got := qualificationExec(t, b, parent.ID, "/usr/local/bin/evs-checkpoint-proof"); got != r.Marker {
		t.Fatal("source not ready")
	}
	t.Logf("source executable ready in %v", time.Since(started))
	for _, owner := range [][2]string{{cfg.TenantID, "expired-run"}, {"another-tenant", cfg.OwnerRunID}} {
		var dest qualificationBrokenUpload
		if err := b.ExportFilesystem(t.Context(), parent.ID, owner[0], owner[1], cfg.DiskMB<<20, &dest); err == nil || dest.called {
			t.Fatal("unowned export was allowed")
		}
		isolated := qualificationConfig(t)
		isolated.TenantID = owner[0]
		if fork, err := b.ForkFilesystem(t.Context(), parent.ID, owner[1], "proof-unowned", isolated, false); err == nil || fork != nil {
			t.Fatal("unowned fork was allowed")
		}
	}
	if err := b.ExportFilesystem(t.Context(), parent.ID, cfg.TenantID, cfg.OwnerRunID, 1, io.Discard); err == nil || !strings.Contains(err.Error(), "exceeds scan reservation") {
		t.Fatalf("limit check failed: %v", err)
	}
	if err := b.ExportFilesystem(t.Context(), parent.ID, cfg.TenantID, cfg.OwnerRunID, cfg.DiskMB<<20, &qualificationBrokenUpload{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("upload failure did not reach the client: %v", err)
	}
	checkQualificationStageReleased(t, b)
	if got := qualificationExec(t, b, parent.ID, "cat", "/workspace/proof"); got != r.Marker {
		t.Fatal("interrupted export lost the source")
	}
	t.Log("stale ownership, tenant mismatch, over-limit export and interrupted upload rejected; source still usable")
	childCfg := qualificationConfig(t)
	start := time.Now()
	child, err := b.ForkFilesystem(t.Context(), parent.ID, cfg.OwnerRunID, "proof-fork", childCfg, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Destroy(context.Background(), child.ID) })
	t.Logf("filesystem fork ready in %v", time.Since(start))
	checkQualificationGuest(t, b, child.ID, r)
	qualificationExec(t, b, child.ID, "sh", "-ec", "echo independent > /workspace/proof")
	if got := qualificationExec(t, b, parent.ID, "cat", "/workspace/proof"); got != r.Marker {
		t.Fatal("child write changed parent")
	}
	f, err := os.OpenFile(filepath.Join(dir, "capture.ext4"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	start = time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Minute)
	defer cancel()
	if err = b.ExportFilesystem(ctx, parent.ID, cfg.TenantID, cfg.OwnerRunID, cfg.DiskMB<<20, io.MultiWriter(f, h)); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	r.Bytes, r.SHA256 = info.Size(), hex.EncodeToString(h.Sum(nil))
	t.Logf("exported %d bytes in %v", r.Bytes, time.Since(start))
	if err = b.Destroy(t.Context(), parent.ID); err != nil {
		t.Fatal(err)
	}
	if got := qualificationExec(t, b, child.ID, "cat", "/workspace/proof"); got != "independent" {
		t.Fatal("parent deletion damaged fork")
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "receipt.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestQualificationFilesystemRestore(t *testing.T) {
	b, dir, host := qualificationBackend(t)
	data, err := os.ReadFile(filepath.Join(dir, "receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r qualificationReceipt
	if err = json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if host == "" || r.HostBoot == "" || host == r.HostBoot {
		t.Fatal("restore qualification needs a different booted host")
	}
	f, err := os.Open(filepath.Join(dir, "capture.ext4"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Minute)
	defer cancel()
	// Exercise both integrity predicates, using a bounded prefix of the actual export.
	prefix := make([]byte, 1<<20)
	if _, err := f.ReadAt(prefix, 0); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(prefix)
	corrupt := bytes.Clone(prefix)
	corrupt[len(corrupt)-1] ^= 1
	for _, candidate := range [][]byte{prefix[:len(prefix)-1], corrupt, append(bytes.Clone(prefix), 0)} {
		if restored, err := b.ImportFilesystem(ctx, "proof-rejected", qualificationConfig(t), int64(len(prefix)), hex.EncodeToString(sum[:]), bytes.NewReader(candidate)); err == nil || !strings.Contains(err.Error(), "integrity check failed") || restored != nil {
			t.Fatalf("invalid transfer reached restore: %v", err)
		}
		checkQualificationStageReleased(t, b)
		if _, err := b.Status(t.Context(), "proof-rejected"); err == nil {
			t.Fatal("failed import created a VM")
		}
	}
	bad := qualificationConfig(t)
	bad.SSHEnabled = true
	if restored, err := b.ImportFilesystem(ctx, "proof-rejected", bad, r.Bytes, r.SHA256, f); err == nil || !strings.Contains(err.Error(), "quarantined") || restored != nil {
		t.Fatalf("SSH import accepted: %v", err)
	}
	t.Log("truncated, altered, oversized and non-quarantined imports rejected without a VM")
	start := time.Now()
	child, err := b.ImportFilesystem(ctx, "proof-restored", qualificationConfig(t), r.Bytes, r.SHA256, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Destroy(context.Background(), child.ID) })
	if got := qualificationExec(t, b, child.ID, "cat", "/workspace/proof"); got != r.Marker {
		t.Fatal("first command failed")
	}
	t.Logf("independent restore first command in %v", time.Since(start))
	checkQualificationGuest(t, b, child.ID, r)
	t.Logf("independent restore reached application readiness in %v", time.Since(start))
}
