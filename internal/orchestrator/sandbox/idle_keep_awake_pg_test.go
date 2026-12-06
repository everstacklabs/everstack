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
	pgscratch.MustExec(t, db, sandboxInstancesDDL, idleCheckerSideTables, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state,last_used_at,auto_stop_minutes) VALUES
		('sbx_agent','s1','t','firecracker','img','running',NOW() - interval '20 minutes',NULL),
		('sbx_idle','s2','t','firecracker','img','running',NOW() - interval '20 minutes',NULL),
		('sbx_custom','s3','t','firecracker','img','running',NOW() - interval '40 minutes',30),
		('sbx_fresh','s4','t','firecracker','img','running',NOW() - interval '1 minute',NULL)`)
	repo := NewRepository(db)
	idle := NewIdleChecker(db)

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

// The row list is read once, then each row may wait on a guest probe. A
// row used again or woken in that gap must not be put to sleep from the
// stale list.
func TestPGIdleCheckerRechecksRowAfterKeepAwake(t *testing.T) {
	db := pgscratch.New(t, "idle_recheck")
	pgscratch.MustExec(t, db, sandboxInstancesDDL, idleCheckerSideTables, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state,last_used_at) VALUES
		('sbx_used','s1','t','firecracker','img','running',NOW() - interval '20 minutes'),
		('sbx_woken','s2','t','firecracker','img','running',NOW() - interval '20 minutes'),
		('sbx_idle','s3','t','firecracker','img','running',NOW() - interval '20 minutes')`)
	repo := NewRepository(db)
	idle := NewIdleChecker(db)
	idle.KeepAwake = func(_ context.Context, id string, _ time.Time, _ time.Duration) bool {
		switch id {
		case "sbx_used":
			pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET last_used_at = NOW() WHERE id = 'sbx_used'`)
		case "sbx_woken":
			pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET lifecycle_state = 'reviving' WHERE id = 'sbx_woken'`)
		}
		return false
	}
	idle.tick(context.Background())

	for id, desire := range map[string]string{"sbx_used": DesireRunning, "sbx_woken": DesireRunning, "sbx_idle": DesireSleeping} {
		if got := loadCommitted(t, repo, id); got.Desired != desire {
			t.Fatalf("%s desired_state = %q, want %q", id, got.Desired, desire)
		}
	}
}

// Rows kept awake stay idle in the table. They must not fill the batch and
// keep a sandbox that just went idle from sleeping.
func TestPGIdleCheckerKeptAwakeRowsDoNotStarveBatch(t *testing.T) {
	db := pgscratch.New(t, "idle_starve")
	pgscratch.MustExec(t, db, sandboxInstancesDDL, idleCheckerSideTables, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state,last_used_at) VALUES
		('sbx_agent','s1','t','firecracker','img','running',NOW() - interval '3 hours'),
		('sbx_new','s2','t','firecracker','img','running',NOW() - interval '16 minutes')`)
	repo := NewRepository(db)
	idle := NewIdleChecker(db)
	idle.BatchSize = 1
	idle.KeepAwake = func(_ context.Context, id string, _ time.Time, _ time.Duration) bool { return id == "sbx_agent" }
	for n := 0; n < 3; n++ {
		idle.tick(context.Background())
	}
	if got := loadCommitted(t, repo, "sbx_new"); got.Desired != DesireSleeping {
		t.Fatalf("sbx_new desired_state = %q; the kept-awake row starved it", got.Desired)
	}
	if got := loadCommitted(t, repo, "sbx_agent"); got.Desired != DesireRunning {
		t.Fatalf("sbx_agent desired_state = %q, want running", got.Desired)
	}
}

// The tables the idle query joins for persistent and keep-warm rows.
const idleCheckerSideTables = `CREATE TABLE agent_sessions(trooper_id uuid, agent_id uuid, tenant_id text, status text);
CREATE TABLE sandbox_crons(sandbox_id text, enabled boolean, auto_recreate boolean);
CREATE TABLE sandbox_webhooks(LIKE sandbox_crons)`

// Rows the budget leaves unasked must not be put to sleep unasked.
func TestPGIdleCheckerSkipsRowsPastKeepAwakeBudget(t *testing.T) {
	db := pgscratch.New(t, "idle_budget")
	pgscratch.MustExec(t, db, sandboxInstancesDDL, idleCheckerSideTables, `INSERT INTO sandbox_instances(id,session_id,tenant_id,backend,image,lifecycle_state,last_used_at) VALUES
		('sbx_slow','s1','t','firecracker','img','running',NOW() - interval '16 minutes'),
		('sbx_later','s2','t','firecracker','img','running',NOW() - interval '30 minutes')`)
	repo := NewRepository(db)
	idle := NewIdleChecker(db)
	idle.KeepAwakeBudget = 50 * time.Millisecond
	idle.KeepAwake = func(ctx context.Context, id string, _ time.Time, _ time.Duration) bool {
		<-ctx.Done() // a guest that never answers
		return false
	}
	idle.tick(context.Background())
	for _, id := range []string{"sbx_slow", "sbx_later"} {
		if got := loadCommitted(t, repo, id); got.Desired != DesireRunning {
			t.Fatalf("%s desired_state = %q; slept without a keep-awake answer", id, got.Desired)
		}
	}
}
