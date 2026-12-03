package firecracker

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestListReturnsEmptySliceWhenNoVMs(t *testing.T) {
	b := &FirecrackerBackend{
		vms: make(map[string]*MicroVM),
	}

	instances, err := b.List(context.Background())
	if err != nil {
		t.Fatalf("List() returned error: %v", err)
	}
	if instances == nil {
		t.Fatalf("List() returned nil slice, expected empty slice")
	}
	if len(instances) != 0 {
		t.Fatalf("List() returned %d instances, expected 0", len(instances))
	}
}

func TestListReturnsRunningVMs(t *testing.T) {
	created := time.Now().UTC()
	expires := created.Add(10 * time.Minute)

	b := &FirecrackerBackend{
		vms: map[string]*MicroVM{
			"sbx-b": {
				ID:        "vm-b",
				Status:    sandbox.StatusRunning,
				Config:    sandbox.InstanceConfig{SessionID: "sess-b", TenantID: "tenant-b"},
				CreatedAt: created,
				ExpiresAt: expires,
			},
			"sbx-a": {
				ID:        "vm-a",
				Status:    sandbox.StatusRunning,
				Config:    sandbox.InstanceConfig{SessionID: "sess-a", TenantID: "tenant-a"},
				CreatedAt: created,
				ExpiresAt: expires,
			},
		},
	}

	instances, err := b.List(context.Background())
	if err != nil {
		t.Fatalf("List() returned error: %v", err)
	}
	if len(instances) != 2 {
		t.Fatalf("List() returned %d instances, expected 2", len(instances))
	}

	// List() sorts by sandbox ID for stable restore behavior.
	if instances[0].ID != "sbx-a" || instances[1].ID != "sbx-b" {
		t.Fatalf("List() returned unexpected ordering: %q, %q", instances[0].ID, instances[1].ID)
	}

	if instances[0].Config.SessionID != "sess-a" || instances[1].Config.SessionID != "sess-b" {
		t.Fatalf("List() lost instance config data: %+v", instances)
	}
}

func TestAssignedCreateReplayUsesOwnedVM(t *testing.T) {
	cfg := sandbox.InstanceConfig{TenantID: "tenant", SessionID: "session", AllocationID: "allocation", OwnerRunID: "live-run"}
	b := &FirecrackerBackend{vms: map[string]*MicroVM{"sandbox": {ID: "vm", Config: cfg, Status: sandbox.StatusRunning, workDir: t.TempDir()}}}
	inst, err := b.Create(context.Background(), "sandbox", cfg)
	if err != nil || inst.ContainerID != "fc-vm" {
		t.Fatalf("replay: %v %v", inst, err)
	}
	for _, other := range []sandbox.InstanceConfig{
		{TenantID: "other", SessionID: "session", AllocationID: "allocation"},
		{TenantID: "tenant", SessionID: "session", AllocationID: "another"},
		{TenantID: "tenant", SessionID: "session", AllocationID: "allocation", OwnerRunID: "previous-run"},
		{TenantID: "tenant", SessionID: "session"},
	} {
		if _, err := b.Create(context.Background(), "sandbox", other); err == nil {
			t.Fatal("a different allocation acquired the existing VM")
		}
	}
}
