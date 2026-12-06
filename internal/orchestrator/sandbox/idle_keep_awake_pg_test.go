package lifecycle

import (
	"context"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
)

// A row the KeepAwake hook vouches for stays running; every other idle
// row is still marked for sleep, and the hook sees each row's own idle
// window and last use.
func TestPGIdleCheckerAsksKeepAwake(t *testing.T) {
	db := pgscratch.New(t, "idle_keep_awake")
	pgscratch.MustExec(t, db, sandboxInstancesDDL, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state,last_used_at,auto_stop_minutes) VALUES
		('sbx_agent','s1','t','firecracker','img','running',NOW() - interval '20 minutes',NULL),
		('sbx_idle','s2','t','firecracker','img','running',NOW() - interval '20 minutes',NULL),
		('sbx_custom','s3','t','firecracker','img','running',NOW() - interval '40 minutes',30),
		('sbx_fresh','s4','t','firecracker','img','running',NOW() - interval '1 minute',NULL)`)
	repo := NewRepository(db)
	idle := NewIdleChecker(db, repo)

	asked := map[string]time.Duration{}
	idle.KeepAwake = func(_ context.Context, id string, lastUsedAt time.Time, window time.Duration) bool {
		if age := time.Since(lastUsedAt); age < 15*time.Minute {
			t.Errorf("%s: hook got last use %s ago, want the row's real value", id, age)
		}
		asked[id] = window
		return id == "sbx_agent"
	}
	idle.tick(context.Background())

	if asked["sbx_agent"] != 15*time.Minute || asked["sbx_custom"] != 30*time.Minute {
		t.Fatalf("hook windows = %v, want default 15m and the row's own 30m", asked)
	}
	if _, ok := asked["sbx_fresh"]; ok {
		t.Fatal("hook was asked about a row that is not idle")
	}
	want := map[string]string{
		"sbx_agent":  DesireRunning,
		"sbx_idle":   DesireSleeping,
		"sbx_custom": DesireSleeping,
		"sbx_fresh":  DesireRunning,
	}
	for id, desire := range want {
		if got := loadCommitted(t, repo, id); got.Desired != desire {
			t.Fatalf("%s desired_state = %q, want %q", id, got.Desired, desire)
		}
	}
}
