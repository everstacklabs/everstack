package scopes

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Test 2: random sequences of the write paths, across two tenants. After
// every operation the open intervals equal the live rows, every closed
// interval is well formed, and every interval of a marked incarnation is
// restricted.
func TestTriggerProperty(t *testing.T) {
	f := newFixture(t, "property")
	for _, seed := range []uint64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			f.t = t
			runProperty(t, f, seed, 150)
		})
	}
}

func runProperty(t *testing.T, f *fixture, seed uint64, steps int) {
	rng := rand.New(rand.NewPCG(seed, seed))
	pick := func(xs []string) string { return xs[rng.IntN(len(xs))] }
	try := func(q string, args ...any) { _, _ = f.db.Exec(q, args...) }
	prefix := fmt.Sprintf("s%d", seed)
	tenants := []string{tenantA, tenantB}
	var machines []string
	envs := map[string][]string{}
	for ti, tenant := range tenants {
		p := fmt.Sprintf("%s-%d", prefix, ti)
		f.project(tenant, p, fmt.Sprintf("shop-%s-%d", prefix, ti))
		envs[tenant] = []string{p + "-prod", p + "-stage"}
		f.env(tenant, p, p+"-prod", "production", "production")
		f.env(tenant, p, p+"-stage", "staging", "standing")
		for c := 0; c < 4; c++ {
			f.component(tenant, p, fmt.Sprintf("%s-c%d", p, c), "sandbox", fmt.Sprintf("c%d", c))
		}
		for m := 0; m < 4; m++ {
			id := fmt.Sprintf("%s-%d-m%d", prefix, ti, m)
			f.machine(id, tenant)
			machines = append(machines, id)
		}
		f.app(fmt.Sprintf("%s-%d-m0", prefix, ti), tenant, p+"-app")
	}
	owner := func(machine string) (string, string) {
		if machine[len(prefix)+1] == '0' {
			return tenantA, prefix + "-0"
		}
		return tenantB, prefix + "-1"
	}
	// The Go writers only place or promote a machine that is live for the
	// writing tenant (placements.go, releases.go:455-466). A write that
	// breaks this is clipped by the reader and closed by the reconciler,
	// which TestFailingTriggerLetsWriteCommit covers.
	live := `EXISTS (SELECT 1 FROM sandbox_instances s WHERE s.id=$5::text AND ` + liveMachine("s", "s.workspace_incarnation", "$1") + `)`
	release := 0
	for step := 0; step < steps; step++ {
		m := pick(machines)
		tenant, p := owner(m)
		comp := fmt.Sprintf("%s-c%d", p, rng.IntN(4))
		env := pick(envs[tenant])
		// Weighted so machines keep coming back into service; an owner
		// change is permanent here and therefore rare.
		ops := []int{0, 0, 0, 2, 3, 3, 4, 5, 5, 6, 8, 8, 8, 10, 11, 12}
		op := ops[rng.IntN(len(ops))]
		if rng.IntN(40) == 0 {
			op = 7
		}
		switch op {
		case 0, 1: // place
			try(`INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,placement_id)
 SELECT $1,$2,$3,$4,'sandbox',$5::text,(SELECT workspace_incarnation FROM sandbox_instances WHERE id=$5::text),$6 WHERE `+live,
				tenant, p, env, comp, m, uuid.NewString())
		case 2: // remove
			try(`DELETE FROM hosting_placements WHERE sandbox_id=$1`, m)
		case 3: // move: delete and insert in one transaction
			tx := f.db.MustBegin()
			_, err := tx.Exec(`DELETE FROM hosting_placements WHERE sandbox_id=$1`, m)
			if err == nil {
				_, err = tx.Exec(`INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,placement_id)
 SELECT $1,$2,$3,$4,'sandbox',$5::text,(SELECT workspace_incarnation FROM sandbox_instances WHERE id=$5::text),$6 WHERE `+live,
					tenant, p, env, comp, m, uuid.NewString())
			}
			if err == nil {
				_ = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		case 4: // update in place, of a live placement only (the Go writers
			// never update in place; the trigger still closes and reopens)
			try(`UPDATE hosting_placements SET environment_id=$2 WHERE sandbox_id=$1 AND EXISTS (SELECT 1 FROM sandbox_instances s
 WHERE s.id=$1 AND `+liveMachine("s", "hosting_placements.incarnation", "hosting_placements.tenant_id")+`)`, m, env)
		case 5: // new incarnation, sometimes followed by the writer's re-point
			inc := uuid.NewString()
			try(`UPDATE sandbox_instances SET workspace_incarnation=$2 WHERE id=$1`, m, inc)
			if rng.IntN(2) == 0 {
				try(`UPDATE hosting_placements SET incarnation=$2 WHERE sandbox_id=$1 AND EXISTS (SELECT 1 FROM sandbox_instances s
 WHERE s.id=$1 AND `+liveMachine("s", "$2", "hosting_placements.tenant_id")+`)`, m, inc)
			}
		case 6: // soft destroy, then revive with a new incarnation
			try(`UPDATE sandbox_instances SET destroyed_at=now() WHERE id=$1`, m)
			try(`UPDATE sandbox_instances SET destroyed_at=NULL,workspace_incarnation=$2 WHERE id=$1`, m, uuid.NewString())
		case 7: // owner change. A change back is not covered by the triggers:
			// TestOwnerChangeBackNeedsReconciler shows the reconciler reopens it.
			try(`UPDATE sandbox_instances SET instance_id='someone-else' WHERE id=$1`, m)
		case 8, 9: // promotion of this tenant's app with random replicas
			release++
			label := p + "-app"
			rid := fmt.Sprintf("%s-r%d", prefix, release)
			try(`INSERT INTO sandbox_app_releases(id,app_label,spec,state) VALUES($1,$2,'{}','building')`, rid, label)
			pool := []string{fmt.Sprintf("%s-m0", p)}
			for _, x := range machines {
				if xt, _ := owner(x); xt == tenant && x != pool[0] && rng.IntN(2) == 0 {
					pool = append(pool, x)
				}
			}
			tx := f.db.MustBegin()
			_, err := tx.Exec(`DELETE FROM sandbox_app_targets t USING sandbox_app_releases r WHERE t.release_id=r.id AND r.app_label=$1`, label)
			for i, x := range pool {
				if err == nil {
					var n int64
					var res interface{ RowsAffected() (int64, error) }
					res, err = tx.Exec(`INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,position,wanted)
 SELECT $5::text,$2,(SELECT workspace_incarnation FROM sandbox_instances WHERE id=$5::text),$3,true
 WHERE $4::text IS NOT NULL AND `+live, tenant, rid, i, "x", x)
					if err == nil {
						n, _ = res.RowsAffected()
						if n == 0 && i == 0 {
							err = fmt.Errorf("origin not live")
						}
					}
				}
			}
			if err == nil {
				_, err = tx.Exec(`UPDATE sandbox_app_releases SET state='live' WHERE id=$1`, rid)
			}
			if err == nil {
				_, err = tx.Exec(`UPDATE sandbox_apps SET active_release=$1,published=true WHERE label=$2`, rid, label)
			}
			if err == nil {
				_ = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		case 10: // unpublish
			f.unpublish(fmt.Sprintf("%s-m0", p), tenant)
		case 11: // prune the oldest release of this app
			try(`DELETE FROM sandbox_app_releases WHERE id=(SELECT id FROM sandbox_app_releases WHERE app_label=$1 ORDER BY created_at,id LIMIT 1)`, p+"-app")
		case 12: // marker
			f.marker(m, tenant)
		}
		f.consistent(tenantA, tenantB)
		var unflagged int
		require.NoError(t, f.db.Get(&unflagged, `SELECT count(*) FROM (
 SELECT sandbox_id,incarnation,restricted FROM hosting_placement_intervals WHERE sandbox_id IS NOT NULL
 UNION ALL SELECT sandbox_id,incarnation,restricted FROM hosting_app_target_intervals) i
 JOIN sandbox_app_private_machines x ON x.sandbox_id=i.sandbox_id AND x.incarnation=i.incarnation
 WHERE NOT i.restricted`))
		require.Zero(t, unflagged, "step %d op %d", step, op)
	}
	// The sequence must actually exercise both tables.
	var closed, targets int
	require.NoError(t, f.db.Get(&closed, `SELECT count(*) FROM hosting_placement_intervals WHERE valid_until IS NOT NULL AND sandbox_id LIKE $1`, prefix+"-%"))
	require.NoError(t, f.db.Get(&targets, `SELECT count(*) FROM hosting_app_target_intervals WHERE sandbox_id LIKE $1`, prefix+"-%"))
	require.Greater(t, closed, 10)
	require.Greater(t, targets, 5)
	t.Logf("seed %d: %d closed placement intervals, %d target intervals", seed, closed, targets)
}
