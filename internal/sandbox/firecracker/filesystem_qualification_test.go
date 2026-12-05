//go:build recoveryqualification

package firecracker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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

func qualificationConfig() sandbox.InstanceConfig {
	return sandbox.InstanceConfig{TenantID: "qualification", SessionID: uuid.NewString(), OwnerRunID: uuid.NewString(), ProvisioningOperationID: uuid.NewString(), NetworkMode: sandbox.NetworkDeny, MemoryMB: 2048, CPULimit: 1, DiskMB: 2048}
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

func TestQualificationFilesystemSource(t *testing.T) {
	b, dir, host := qualificationBackend(t)
	cfg := qualificationConfig()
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
	r.MachineID = qualificationExec(t, b, parent.ID, "cat", "/etc/machine-id")
	if r.MachineID == "" || r.GuestBoot == "" {
		t.Fatal("source identity unavailable")
	}
	qualificationExec(t, b, parent.ID, "sh", "-ec", `mkdir -p /workspace
printf '%s\n' "$1" > /workspace/proof
printf '#!/bin/sh\nprintf "%%s\\n" "%s"\n' "$1" > /usr/local/bin/evs-checkpoint-proof
chmod 755 /usr/local/bin/evs-checkpoint-proof`, "sh", r.Marker)
	childCfg := qualificationConfig()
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
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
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
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	start := time.Now()
	child, err := b.ImportFilesystem(ctx, "proof-restored", qualificationConfig(), r.Bytes, r.SHA256, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Destroy(context.Background(), child.ID) })
	checkQualificationGuest(t, b, child.ID, r)
	t.Logf("independent restore reached application readiness in %v", time.Since(start))
}
