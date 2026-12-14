package sandbox

import (
	"context"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
)

// Each ad hoc code scorer allocates a fresh sandbox. Once its container is
// gone, the next test must be able to use that slot, even without a reconciler.
func TestDirectCleanupReleasesScorerCapacity(t *testing.T) {
	t.Setenv("EVS_SANDBOX_RECONCILER_ENABLED", "false")
	db := migratedpg.New(t, "direct_cleanup")
	m := &SandboxManager{db: db}
	const id = "sbx_eval-playground-example"
	if _, err := db.Exec(`INSERT INTO sandbox_instances
		(id, session_id, tenant_id, backend, image, status, lifecycle_state, desired_state)
		VALUES ($1, 'eval-playground-example', 'org-a', 'docker', 'python', 'running', 'running', 'running')`, id); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		n, err := m.ConcurrentSandboxCount(context.Background(), "org-a", "")
		if err != nil || n != want {
			t.Fatalf("reserved slots = %d, %v, want %d", n, err, want)
		}
	}
	check(1)
	var runID string
	if err := db.Get(&runID, "SELECT workspace_run_id FROM sandbox_instances WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	if err := m.finishDirectCleanup(id, runID, errors.New("cleanup unconfirmed"), "manual"); err != nil {
		t.Fatal(err)
	}
	check(1)
	if err := m.finishDirectCleanup(id, runID, nil, "manual"); err != nil {
		t.Fatal(err)
	}
	check(0)
	var lifecycle, desired string
	if err := db.QueryRow(`SELECT lifecycle_state, desired_state FROM sandbox_instances WHERE id=$1 AND destroyed_at IS NOT NULL`, id).Scan(&lifecycle, &desired); err != nil {
		t.Fatal(err)
	}
	if lifecycle != LifecycleTerminated || desired != LifecycleTerminated {
		t.Fatalf("lifecycle = %s, desired = %s after cleanup", lifecycle, desired)
	}

	// Older direct destroys stamped destroyed_at but left the lifecycle
	// running. Do not strand these slots or mask open billing windows.
	if _, err := db.Exec(`UPDATE sandbox_instances SET lifecycle_state='running', desired_state='running' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	check(0)
	if _, err := db.Exec(`UPDATE sandbox_instances SET billing_started_at=NOW() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	check(1)
}
