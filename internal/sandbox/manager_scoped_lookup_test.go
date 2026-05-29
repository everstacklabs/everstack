package sandbox

import "testing"

// TestGetBySandboxIDOrNameScoped_TenantIsolation proves the scoped in-memory
// lookup does not let a caller in one tenant resolve another tenant's sandbox
// by exact id or by a colliding name. In cloud multi-instance mode the tenant
// id is the instance id, so this is the instance-isolation guarantee.
func TestGetBySandboxIDOrNameScoped_TenantIsolation(t *testing.T) {
	t.Parallel()

	// Two tenants/instances each own a running sandbox named "web".
	m := &SandboxManager{
		instancesBySandbox: map[string]*Instance{
			"sbx-a": {
				ID:             "sbx-a",
				Name:           "web",
				LifecycleState: LifecycleRunning,
				Config:         InstanceConfig{TenantID: "tenant-a", SessionID: "sess-a"},
			},
			"sbx-b": {
				ID:             "sbx-b",
				Name:           "web",
				LifecycleState: LifecycleRunning,
				Config:         InstanceConfig{TenantID: "tenant-b", SessionID: "sess-b"},
			},
		},
	}

	t.Run("exact id is scoped to owner", func(t *testing.T) {
		if _, ok := m.GetBySandboxIDOrNameScoped("sbx-b", "tenant-a"); ok {
			t.Fatal("tenant-a must not resolve tenant-b's sandbox by exact id")
		}
		inst, ok := m.GetBySandboxIDOrNameScoped("sbx-b", "tenant-b")
		if !ok || inst.ID != "sbx-b" {
			t.Fatal("tenant-b must resolve its own sandbox by exact id")
		}
	})

	t.Run("colliding name resolves only within the caller tenant", func(t *testing.T) {
		instA, ok := m.GetBySandboxIDOrNameScoped("web", "tenant-a")
		if !ok || instA.ID != "sbx-a" {
			t.Fatalf("tenant-a should resolve its own 'web' (sbx-a), got ok=%v inst=%v", ok, instA)
		}
		instB, ok := m.GetBySandboxIDOrNameScoped("web", "tenant-b")
		if !ok || instB.ID != "sbx-b" {
			t.Fatalf("tenant-b should resolve its own 'web' (sbx-b), got ok=%v inst=%v", ok, instB)
		}
	})

	t.Run("unknown tenant resolves nothing", func(t *testing.T) {
		if _, ok := m.GetBySandboxIDOrNameScoped("web", "tenant-c"); ok {
			t.Fatal("a tenant with no sandboxes must resolve nothing")
		}
		if _, ok := m.GetBySandboxIDOrNameScoped("sbx-a", "tenant-c"); ok {
			t.Fatal("a tenant with no sandboxes must not resolve by exact id either")
		}
	})

	t.Run("empty tenant fails closed", func(t *testing.T) {
		if _, ok := m.GetBySandboxIDOrNameScoped("sbx-a", ""); ok {
			t.Fatal("empty tenant must never match")
		}
		if _, ok := m.GetBySandboxIDOrNameScoped("web", ""); ok {
			t.Fatal("empty tenant must never match by name")
		}
	})

	t.Run("unscoped lookup still crosses tenants (documents the gap the scoped form closes)", func(t *testing.T) {
		// The unscoped form is retained for internal/system callers; confirm it
		// behaves as before so we know the scoped form is the actual guard.
		if _, ok := m.GetBySandboxIDOrName("sbx-b"); !ok {
			t.Fatal("unscoped exact-id lookup should still resolve")
		}
	})
}
