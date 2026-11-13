package sandbox

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateUserSandboxIdentityRejectsFunctionPrefix(t *testing.T) {
	for name, identity := range map[string][2]string{
		"session": {"  FN-session-a", "safe-name"},
		"name":    {"safe-session", " Fn-name-a "},
	} {
		t.Run(name, func(t *testing.T) {
			err := ValidateUserSandboxIdentity(identity[0], identity[1])
			if err == nil || !strings.Contains(err.Error(), "reserved prefix") {
				t.Fatalf("error = %v, want reserved prefix validation", err)
			}
			if !IsValidationError(err) {
				t.Fatalf("error type = %T, want validation error", err)
			}
		})
	}
	if err := ValidateUserSandboxIdentity("safe-session", "safe-name"); err != nil {
		t.Fatalf("safe identity: %v", err)
	}
}

func TestSandboxManagerEntryPointsRejectFunctionPrefix(t *testing.T) {
	manager := &SandboxManager{}
	if _, err := manager.getOrCreateImpl(context.Background(), " FN-session", "tenant-a", "", SandboxConfig{}, false); err == nil {
		t.Fatal("getOrCreateImpl accepted reserved session")
	}
	if _, err := manager.getOrCreateImpl(context.Background(), "session-a", "tenant-a", "", SandboxConfig{Name: " fn-name"}, false); err == nil {
		t.Fatal("getOrCreateImpl accepted reserved name")
	}
	if _, err := manager.GetOrCreateTrooper(context.Background(), "agent-a", "fn-session", "tenant-a", SandboxConfig{}); err == nil {
		t.Fatal("trooper creation accepted reserved session")
	}
	if _, err := manager.GetOrRecreate(context.Background(), "fn-session", "tenant-a", json.RawMessage(`{}`)); err == nil {
		t.Fatal("recreate accepted reserved session")
	}
	if _, err := manager.RestoreFromR2Snapshot(context.Background(), "sbx-a", "fn-session", "tenant-a", "agent-a"); err == nil {
		t.Fatal("snapshot restore accepted reserved session")
	}
}

func TestCreateBackendInstanceRejectsReservedStoredIdentity(t *testing.T) {
	manager := &SandboxManager{backend: &functionExclusionBackend{}}
	if _, err := manager.createBackendInstance(context.Background(), "sbx-a", InstanceConfig{SessionID: "session-a", Name: "FN-name"}); err == nil {
		t.Fatal("backend create accepted reserved stored name")
	}
}
