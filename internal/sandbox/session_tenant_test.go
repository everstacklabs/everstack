package sandbox

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A cron job or webhook of tenant-a that points at tenant-b's session must
// be refused before it touches the sandbox: no keep-warm, no fresh idle
// clock, and no destroy-and-recreate under tenant-a's name. Until 2026-12-06
// GetOrRecreate did all three before the scheduler noticed the mismatch.
func TestGetOrRecreateRefusesAnotherTenantsSessionUntouched(t *testing.T) {
	lastUsed := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	running := &Instance{ID: "sbx_run", Status: StatusRunning, LastUsedAt: lastUsed,
		Config: InstanceConfig{TenantID: "tenant-b", SessionID: "run"}}
	stopped := &Instance{ID: "sbx_stop", Status: StatusStopped, LastUsedAt: lastUsed,
		Config: InstanceConfig{TenantID: "tenant-b", SessionID: "stop"}}
	m := &SandboxManager{}
	m.SeedSessionsForTest(map[string]*Instance{"run": running, "stop": stopped})
	ctx := context.Background()

	for _, session := range []string{"run", "stop"} {
		inst, err := m.GetOrRecreate(ctx, session, "tenant-a", []byte(`{}`))
		if !errors.Is(err, ErrSessionOwnedElsewhere) || inst != nil {
			t.Fatalf("%s: GetOrRecreate = %v, %v; want ErrSessionOwnedElsewhere", session, inst, err)
		}
	}
	if running.KeepWarm || !running.LastUsedAt.Equal(lastUsed) {
		t.Fatalf("refused call touched the running sandbox: keepWarm=%v lastUsed=%v", running.KeepWarm, running.LastUsedAt)
	}
	if m.instances["stop"] != stopped || stopped.Status != StatusStopped {
		t.Fatalf("refused call replaced the stopped sandbox: %+v", m.instances["stop"])
	}
	if _, err := m.GetOrRecreate(ctx, "run", "", []byte(`{}`)); !errors.Is(err, ErrSessionOwnedElsewhere) {
		t.Fatalf("a job with no tenant must be refused, got %v", err)
	}
}

func TestGetOrRecreateKeepsTheOwnersRunningSandboxWarm(t *testing.T) {
	inst := &Instance{ID: "sbx_run", Status: StatusRunning,
		Config: InstanceConfig{TenantID: "tenant-a", SessionID: "run"}}
	m := &SandboxManager{}
	m.SeedSessionsForTest(map[string]*Instance{"run": inst})

	got, err := m.GetOrRecreate(context.Background(), "run", "tenant-a", []byte(`{}`))
	if err != nil || got != inst {
		t.Fatalf("GetOrRecreate = %v, %v; want the owner's sandbox", got, err)
	}
	if !inst.KeepWarm || inst.LastUsedAt.IsZero() {
		t.Fatalf("owner's sandbox not kept warm: keepWarm=%v lastUsed=%v", inst.KeepWarm, inst.LastUsedAt)
	}
}

// GetOrCreate destroys a stopped or outdated entry to make room for a new
// one. It must never do that to another tenant's sandbox.
func TestGetOrCreateRefusesAnotherTenantsSession(t *testing.T) {
	stopped := &Instance{ID: "sbx_stop", Status: StatusStopped,
		Config: InstanceConfig{TenantID: "tenant-b", SessionID: "stop"}}
	m := &SandboxManager{}
	m.SeedSessionsForTest(map[string]*Instance{"stop": stopped})

	if _, err := m.GetOrCreate(context.Background(), "stop", "tenant-a", SandboxConfig{Enabled: true}); !errors.Is(err, ErrSessionOwnedElsewhere) {
		t.Fatalf("GetOrCreate = %v; want ErrSessionOwnedElsewhere", err)
	}
	if m.instances["stop"] != stopped {
		t.Fatal("refused call removed the other tenant's sandbox")
	}
}
