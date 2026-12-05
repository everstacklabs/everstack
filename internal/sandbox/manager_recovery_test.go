package sandbox

import (
	"context"
	"io"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox/snapshot"
	"github.com/jmoiron/sqlx"
)

func TestWakeIdentityRetriesStayStableAndNextWakeRotates(t *testing.T) {
	m := &SandboxManager{}
	previous := InstanceConfig{TenantID: "tenant", OwnerRunID: "previous", Fork: &FilesystemForkSpec{}, Restore: &FilesystemRestoreSpec{}}
	first, retry := previous, previous
	if err := m.prepareWakeIdentity(context.Background(), "sandbox", &first); err != nil {
		t.Fatal(err)
	}
	if err := m.prepareWakeIdentity(context.Background(), "sandbox", &retry); err != nil {
		t.Fatal(err)
	}
	if first.OwnerRunID == previous.OwnerRunID || first.OwnerRunID != retry.OwnerRunID || first.ProvisioningOperationID != retry.ProvisioningOperationID || first.Fork != nil || first.Restore != nil {
		t.Fatal("wake identity is not fresh, retryable and free of provisioning specs")
	}
	next := first
	if err := m.prepareWakeIdentity(context.Background(), "sandbox", &next); err != nil {
		t.Fatal(err)
	}
	if next.OwnerRunID == first.OwnerRunID || next.ProvisioningOperationID == first.ProvisioningOperationID {
		t.Fatal("separate wakes reused a guest run")
	}
}

type recoveryCapableBackend struct{ Backend }

func (recoveryCapableBackend) ExportFilesystem(context.Context, string, string, string, int64, io.Writer) error {
	return nil
}
func (recoveryCapableBackend) ImportFilesystem(context.Context, string, InstanceConfig, int64, string, io.Reader) (*Instance, error) {
	return nil, nil
}

func TestRecoveryRollbackKeepsExistingRestoreCapability(t *testing.T) {
	m := &SandboxManager{db: &sqlx.DB{}, backend: recoveryCapableBackend{}, r2Snapshots: snapshot.NewFromObjectStore(nil, "test")}
	t.Setenv("EVS_SANDBOX_RECOVERY_ENABLED", "true")
	if !m.RecoveryAvailable() || !m.RecoveryEnabled() {
		t.Fatal("configured recovery is unavailable")
	}
	t.Setenv("EVS_SANDBOX_RECOVERY_ENABLED", "false")
	if m.RecoveryEnabled() || !m.RecoveryAvailable() {
		t.Fatal("disabling capture stranded existing restore points")
	}
	m.r2Snapshots = &snapshot.Disabled{}
	if m.RecoveryAvailable() {
		t.Fatal("advertised recovery without storage")
	}
}
