package firecracker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

func TestFilesystemImportVerifiesBeforeBootAndCleansStaging(t *testing.T) {
	for _, content := range []string{"short", "corrupt bytes", "expected disk and extra bytes"} {
		t.Run(content, func(t *testing.T) {
			b, _, cfg := forkHarness(t)
			cfg.DiskMB = 1
			payload := []byte("expected disk")
			_, err := b.ImportFilesystem(context.Background(), "child", cfg, int64(len(payload)), fmt.Sprintf("%x", sha256.Sum256(payload)), bytes.NewBufferString(content))
			if err == nil {
				t.Fatal("booted an unverified disk")
			}
			if b.pool.active != 1 || b.vms["child"] != nil {
				t.Fatal("invalid disk consumed a VM slot")
			}
			stage, cleanup, err := b.filesystemStage(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			entries, err := os.ReadDir(stage + "/..")
			if err != nil || len(entries) != 1 {
				t.Fatalf("failed transfer left staging data: %d %v", len(entries), err)
			}
		})
	}
}

func TestFilesystemImportPreservesFilesAndRetryIdentity(t *testing.T) {
	b, _, cfg := forkHarness(t)
	cfg.DiskMB = 1
	payload := []byte("tools and files")
	sum := fmt.Sprintf("%x", sha256.Sum256(payload))
	for range 2 {
		if _, err := b.ImportFilesystem(context.Background(), "child", cfg, int64(len(payload)), sum, bytes.NewReader(payload)); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(b.vms["child"].RootfsPath)
	if err != nil || !bytes.Equal(data, payload) || b.pool.active != 2 {
		t.Fatalf("import lost disk or duplicated compute: %q %v slots=%d", data, err, b.pool.active)
	}
	// Ordinary creates also carry a run identity, without a recovery operation.
	vm := b.vms["child"]
	vm.Config.ProvisioningOperationID = ""
	cfg.ProvisioningOperationID = ""
	if _, err := b.Create(context.Background(), "child", cfg); err != nil {
		t.Fatalf("ordinary create could not replay a known run: %v", err)
	}
	cfg.OwnerRunID = "different-run"
	if _, err := b.Create(context.Background(), "child", cfg); err == nil {
		t.Fatal("ordinary create adopted another run")
	}
}
