package scopes

import (
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Test 1: every write path keeps the open intervals equal to the live rows
// and closes what it removes, with the history the operations imply.
func TestWritePathsMatchPlacementHistory(t *testing.T) {
	f := newFixture(t, "write_paths")
	f.stack(tenantA, "a")
	f.machine("web-1", tenantA)
	f.machine("web-2", tenantA)
	f.machine("web-3", tenantA)

	// place
	web := f.place(tenantA, "ap", "aprod", "aweb", "app", "web-1")
	db := f.placeService(tenantA, "ap", "aprod", "adb", "postgres", "svc-1")
	f.consistent(tenantA)
	require.Equal(t, []interval{{web, true, false, false, "aprod", "web-1", "inc-1"}}, f.intervals(web))

	// move: there is no move writer. Store.Remove deletes the component
	// (placements.go:253), which cascades to its placement, then Store.Place
	// claims a new component and inserts a placement with a new id
	// (placements.go:118,181). Run both in one transaction, the stricter case
	// of the two separate requests.
	tx := f.db.MustBegin()
	tx.MustExec(`DELETE FROM hosting_components WHERE tenant_id=$1 AND project_id='ap' AND id='aweb'`, tenantA)
	tx.MustExec(`INSERT INTO hosting_components(tenant_id,project_id,id,kind,slug,name) VALUES($1,'ap','aweb2','app','web','web')`, tenantA)
	var moved string
	require.NoError(t, tx.Get(&moved, `INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,sandbox_id,incarnation,service_id)
 VALUES($1,'ap','astage','aweb2','app','web-1','inc-1',NULL) RETURNING placement_id::text`, tenantA))
	require.NoError(t, tx.Commit())
	f.consistent(tenantA)
	require.Equal(t, []interval{{web, false, false, false, "aprod", "web-1", "inc-1"}}, f.intervals(web))
	require.Equal(t, []interval{{moved, true, false, false, "astage", "web-1", "inc-1"}}, f.intervals(moved))

	// an in-place update of an identity column closes and reopens
	f.exec(`UPDATE hosting_placements SET environment_id='aprod' WHERE placement_id=$1`, moved)
	f.consistent(tenantA)
	got := f.intervals(moved)
	require.Len(t, got, 2)
	require.Equal(t, "astage", got[0].Environment)
	require.False(t, got[0].Open)
	require.Equal(t, "aprod", got[1].Environment)
	require.True(t, got[1].Open)

	// remove: Store.Remove deletes the component and the FK cascades
	f.exec(`DELETE FROM hosting_components WHERE tenant_id=$1 AND project_id='ap' AND id='adb'`, tenantA)
	f.consistent(tenantA)
	require.False(t, f.intervals(db)[0].Open)
	require.False(t, f.intervals(db)[0].Uncertain)

	// release promotion with a replica, then a second promotion
	f.app("web-1", tenantA, "web-label")
	f.release("r1", "web-label")
	f.promote("web-label", "r1", "web-1", "web-2")
	f.consistent(tenantA)
	f.release("r2", "web-label")
	f.promote("web-label", "r2", "web-1", "web-3")
	f.consistent(tenantA)
	require.Equal(t, []targetInterval{{"web-2", "r1", false, false, false}}, f.targets("web-2"))
	require.Equal(t, []targetInterval{{"web-1", "r1", false, false, false}, {"web-1", "r2", true, false, false}}, f.targets("web-1"))

	// release pruning (releases.go:280) cascades the targets of a release
	f.release("r3", "web-label")
	f.promote("web-label", "r3", "web-1", "web-2")
	f.exec(`DELETE FROM sandbox_app_releases WHERE id='r3'`)
	f.consistent(tenantA)
	require.False(t, f.targets("web-2")[1].Open)

	// unpublish (apps.go:286)
	f.release("r4", "web-label")
	f.promote("web-label", "r4", "web-1", "web-2")
	f.unpublish("web-1", tenantA)
	f.consistent(tenantA)
	for _, ti := range append(f.targets("web-1"), f.targets("web-2")...) {
		require.False(t, ti.Open)
	}

	// private marker insert restricts both tables, open and closed
	f.release("r5", "web-label")
	f.exec(`UPDATE sandbox_apps SET published=true WHERE label='web-label'`)
	f.promote("web-label", "r5", "web-1", "web-2")
	f.marker("web-2", tenantA)
	f.consistent(tenantA)
	for _, ti := range f.targets("web-2") {
		require.True(t, ti.Restricted)
	}
	for _, ti := range f.targets("web-1") {
		require.False(t, ti.Restricted)
	}
}

func TestMachineAndCascadeWritePaths(t *testing.T) {
	f := newFixture(t, "machine_paths")
	f.stack(tenantA, "a")
	for _, id := range []string{"m-soft", "m-inc", "m-owner", "m-del", "m-env", "m-proj"} {
		f.machine(id, tenantA)
	}
	f.component(tenantA, "ap", "c2", "sandbox", "c2")
	f.component(tenantA, "ap", "c3", "sandbox", "c3")
	f.component(tenantA, "ap", "c4", "sandbox", "c4")
	f.component(tenantA, "ap", "c5", "sandbox", "c5")
	soft := f.place(tenantA, "ap", "aprod", "aweb", "app", "m-soft")
	inc := f.place(tenantA, "ap", "aprod", "c2", "sandbox", "m-inc")
	owner := f.place(tenantA, "ap", "aprod", "c3", "sandbox", "m-owner")
	del := f.place(tenantA, "ap", "aprod", "c4", "sandbox", "m-del")
	envPl := f.place(tenantA, "ap", "astage", "c5", "sandbox", "m-env")
	f.consistent(tenantA)

	// soft destroy
	f.exec(`UPDATE sandbox_instances SET destroyed_at=now() WHERE id='m-soft'`)
	// new incarnation
	f.exec(`UPDATE sandbox_instances SET workspace_incarnation='inc-2' WHERE id='m-inc'`)
	// owner change through instance_id
	f.exec(`UPDATE sandbox_instances SET instance_id=$1 WHERE id='m-owner'`, tenantB)
	// sandbox delete cascades the placement
	f.exec(`DELETE FROM sandbox_instances WHERE id='m-del'`)
	// environment delete cascades its placements
	f.exec(`DELETE FROM hosting_environments WHERE id='astage'`)
	f.consistent(tenantA, tenantB)
	for _, p := range []string{soft, inc, owner, del, envPl} {
		got := f.intervals(p)
		require.Len(t, got, 1, p)
		require.False(t, got[0].Open, p)
		require.False(t, got[0].Uncertain, p)
	}

	// No Go writer updates a placement in place today; this covers the
	// trigger's UPDATE path for a re-pointed incarnation.
	f.exec(`UPDATE hosting_placements SET incarnation='inc-2' WHERE placement_id=$1`, inc)
	f.consistent(tenantA)
	require.True(t, f.intervals(inc)[1].Open)
	require.Equal(t, "inc-2", f.intervals(inc)[1].Incarnation)

	// project delete cascades everything left
	f.exec(`DELETE FROM hosting_projects WHERE id='ap'`)
	f.consistent(tenantA)
	var open int
	require.NoError(t, f.db.Get(&open, `SELECT count(*) FROM hosting_placement_intervals WHERE valid_until IS NULL`))
	require.Zero(t, open)
}

func TestProductWritePaths(t *testing.T) {
	f := newFixture(t, "product_paths")
	f.stack(tenantA, "a")
	fn := uuid.NewString()
	bucket := uuid.NewString()
	pf := f.placeProduct(tenantA, "ap", "aprod", "fc", "function", fn, "fn")
	pb := f.placeProduct(tenantA, "ap", "aprod", "bc", "bucket", bucket, "files")
	f.consistent(tenantA)
	require.Equal(t, []interval{{pf, true, false, false, "aprod", "", ""}}, f.intervals(pf))

	// product edit remove (product_edits.go:338)
	f.exec(`DELETE FROM hosting_product_placements WHERE tenant_id=$1 AND project_id='ap' AND environment_id='aprod'
 AND component_id='fc' AND placement_id=$2 AND kind='function'`, tenantA, pf)
	// bucket remove (buckets/remove.go:94)
	f.exec(`DELETE FROM hosting_product_placements
 WHERE tenant_id=$1 AND project_id='ap' AND environment_id='aprod' AND kind='bucket' AND resource_id=$2
 AND component_id='bc' AND placement_id=$3`, tenantA, bucket, pb)
	f.consistent(tenantA)
	require.False(t, f.intervals(pf)[0].Open)
	require.False(t, f.intervals(pb)[0].Open)

	// an in-place edit of an identity column closes and reopens
	p2 := f.placeProduct(tenantA, "ap", "aprod", "fc2", "site", uuid.NewString(), "site")
	f.exec(`UPDATE hosting_product_placements SET environment_id='astage' WHERE placement_id=$1`, p2)
	f.consistent(tenantA)
	require.Len(t, f.intervals(p2), 2)
}

// Test 3: closes during cascades, from sandbox_instances and from a release.
func TestCascadeCloses(t *testing.T) {
	f := newFixture(t, "cascades")
	f.stack(tenantA, "a")
	f.machine("o", tenantA)
	f.machine("r", tenantA)
	p := f.place(tenantA, "ap", "aprod", "aweb", "app", "o")
	f.app("o", tenantA, "lab")
	f.release("r1", "lab")
	f.promote("lab", "r1", "o", "r")
	f.marker("r", tenantA)
	f.consistent(tenantA)

	// The release cascade removes the targets; the intervals close.
	f.exec(`DELETE FROM sandbox_app_releases WHERE id='r1'`)
	f.consistent(tenantA)
	require.False(t, f.targets("r")[0].Open)
	require.False(t, f.targets("o")[0].Open)

	// The machine cascade removes the app, the releases, the targets, the
	// marker and the placement in one statement.
	f.release("r2", "lab")
	f.promote("lab", "r2", "o", "r")
	f.exec(`DELETE FROM sandbox_instances WHERE id='o'`)
	f.consistent(tenantA)
	require.False(t, f.intervals(p)[0].Open)
	for _, ti := range append(f.targets("o"), f.targets("r")...) {
		require.False(t, ti.Open)
	}
	// Test 7: the deleted private copy stays restricted after its marker cascades.
	f.exec(`DELETE FROM sandbox_instances WHERE id='r'`)
	var markers int
	require.NoError(t, f.db.Get(&markers, `SELECT count(*) FROM sandbox_app_private_machines WHERE sandbox_id='r'`))
	require.Zero(t, markers)
	for _, ti := range f.targets("r") {
		require.True(t, ti.Restricted)
	}
}

// Test 4: a failing trigger never fails the write; the reader clips.
func TestFailingTriggerLetsWriteCommit(t *testing.T) {
	f := newFixture(t, "trigger_fails")
	f.stack(tenantA, "a")
	f.machine("m", tenantA)
	p := f.place(tenantA, "ap", "aprod", "aweb", "app", "m")
	// Make every close fail: a closed row is rejected.
	f.exec(`ALTER TABLE hosting_placement_intervals ADD CONSTRAINT test_no_close CHECK (valid_until IS NULL) NOT VALID`)
	f.exec(`DELETE FROM hosting_components WHERE tenant_id=$1 AND project_id='ap' AND id='aweb'`, tenantA)
	var n int
	require.NoError(t, f.db.Get(&n, `SELECT count(*) FROM hosting_placements WHERE placement_id=$1`, p))
	require.Zero(t, n, "the write committed")
	got := f.intervals(p)
	require.True(t, got[0].Open, "the close was lost")
	f.exec(`ALTER TABLE hosting_placement_intervals DROP CONSTRAINT test_no_close`)

	// The reader clips the open, no longer live interval at verified_through.
	var until, through string
	require.NoError(t, f.db.Get(&through, `SELECT verified_through::text FROM hosting_placement_intervals WHERE placement_id=$1`, p))
	svc := f.service(tenantA)
	require.NoError(t, f.db.Get(&until, `WITH lp AS (SELECT * FROM (`+livePlacements+`) l WHERE l.tenant_id=$1)
 SELECT (CASE WHEN EXISTS (SELECT 1 FROM lp l WHERE `+placementIdentity+`) THEN now() ELSE i.verified_through END)::text
 FROM hosting_placement_intervals i WHERE i.tenant_id=$1 AND i.placement_id=$2`, tenantA, p))
	require.Equal(t, through, until)

	// Make every open fail: a failed insert leaves the placement unrecorded.
	f.exec(`ALTER TABLE hosting_placement_intervals ADD CONSTRAINT test_no_open CHECK (valid_until IS NOT NULL) NOT VALID`)
	f.component(tenantA, "ap", "aweb2", "app", "web")
	p2 := f.place(tenantA, "ap", "astage", "aweb2", "app", "m")
	require.Empty(t, f.intervals(p2))
	f.exec(`ALTER TABLE hosting_placement_intervals DROP CONSTRAINT test_no_open`)

	// The reconciler repairs both: closes the stale one uncertain, opens
	// the missed one from now, uncertain, never backdated.
	pass, err := svc.Reconcile(t.Context(), tenantA)
	require.NoError(t, err)
	require.True(t, pass.Won)
	require.Equal(t, 2, pass.Repairs)
	t.Logf("causes %v", pass.Causes)
	require.Equal(t, map[string]int{CauseOpenMissed: 1, CauseCloseMissed: 1}, pass.Causes)
	require.Equal(t, 2, pass.Drift())
	f.consistent(tenantA)
	require.True(t, f.intervals(p)[0].Uncertain)
	require.True(t, f.intervals(p2)[0].Uncertain)
	require.True(t, f.intervals(p2)[0].Open)
	var backdated bool
	require.NoError(t, f.db.Get(&backdated, `SELECT valid_from < (SELECT placed_at FROM hosting_placements WHERE placement_id=$1)
 FROM hosting_placement_intervals WHERE placement_id=$1`, p2))
	require.False(t, backdated)
}

// Test 5: a stale open target does not block the next open. It is closed at
// its verified_through and marked uncertain.
func TestStaleOpenTargetDoesNotBlock(t *testing.T) {
	f := newFixture(t, "stale_target")
	f.stack(tenantA, "a")
	f.machine("o", tenantA)
	f.machine("r", tenantA)
	f.app("o", tenantA, "lab")
	f.release("r1", "lab")
	f.promote("lab", "r1", "o", "r")
	// Lose the close of r's target.
	f.exec(`ALTER TABLE sandbox_app_targets DISABLE TRIGGER hosting_intervals_target`)
	f.exec(`DELETE FROM sandbox_app_targets WHERE sandbox_id='r'`)
	f.exec(`ALTER TABLE sandbox_app_targets ENABLE TRIGGER hosting_intervals_target`)
	var through string
	require.NoError(t, f.db.Get(&through, `SELECT verified_through::text FROM hosting_app_target_intervals WHERE sandbox_id='r'`))
	f.release("r2", "lab")
	f.promote("lab", "r2", "o", "r")
	got := f.targets("r")
	require.Len(t, got, 2)
	require.False(t, got[0].Open)
	require.True(t, got[0].Uncertain)
	require.True(t, got[1].Open)
	var until string
	require.NoError(t, f.db.Get(&until, `SELECT valid_until::text FROM hosting_app_target_intervals WHERE sandbox_id='r' AND release_id='r1'`))
	require.Equal(t, through, until)
	f.consistent(tenantA)
}

// Test 9: a failing marker trigger fails the variables save.
func TestFailingMarkerTriggerFailsTheSave(t *testing.T) {
	f := newFixture(t, "marker_fails")
	f.stack(tenantA, "a")
	f.machine("m", tenantA)
	f.place(tenantA, "ap", "aprod", "aweb", "app", "m")
	f.exec(`ALTER TABLE hosting_placement_intervals ADD CONSTRAINT test_never_private CHECK (NOT restricted) NOT VALID`)
	tx := f.db.MustBegin()
	defer tx.Rollback()
	_, err := tx.Exec(`INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id)
 VALUES('m','inc-1',$1) ON CONFLICT DO NOTHING`, tenantA)
	require.ErrorContains(t, err, "test_never_private")
}

// Test 10: the rollback migration disables every interval trigger except
// the marker trigger.
func TestRollbackKeepsMarkerTrigger(t *testing.T) {
	f := newFixture(t, "rollback")
	off, err := os.ReadFile("internal/hosting/scopes/testdata/hosting_placement_intervals_off.up.sql")
	require.NoError(t, err)
	tx := f.db.MustBegin()
	tx.MustExec(string(off))
	require.NoError(t, tx.Commit())
	var states []struct {
		Name    string `db:"tgname"`
		Enabled string `db:"tgenabled"`
	}
	require.NoError(t, f.db.Select(&states, `SELECT tgname,tgenabled::text FROM pg_trigger WHERE tgname LIKE 'hosting_intervals_%' ORDER BY 1`))
	require.Len(t, states, 6)
	for _, s := range states {
		if s.Name == "hosting_intervals_marker" {
			require.Equal(t, "O", s.Enabled, s.Name)
		} else {
			require.Equal(t, "D", s.Enabled, s.Name)
		}
	}
	// With the others off, a marker still restricts existing intervals.
	f.stack(tenantA, "a")
	f.machine("m", tenantA)
	f.exec(`INSERT INTO hosting_placement_intervals(tenant_id,placement_id,project_id,environment_id,component_id,kind,
 resource_id,sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through)
 VALUES($1,gen_random_uuid(),'ap','aprod','aweb','app','m','m','inc-1','backend',false,now(),now())`, tenantA)
	f.marker("m", tenantA)
	var restricted bool
	require.NoError(t, f.db.Get(&restricted, `SELECT restricted FROM hosting_placement_intervals WHERE sandbox_id='m'`))
	require.True(t, restricted)
}

// The down migration refuses to drop recorded history.
func TestIntervalsDownMigrationRefusesHistory(t *testing.T) {
	f := newFixture(t, "down")
	down, err := os.ReadFile("internal/database/migrations/sql/postgres/hosting_placement_intervals_20261218190000/down.sql")
	require.NoError(t, err)
	f.stack(tenantA, "a")
	f.machine("m", tenantA)
	f.place(tenantA, "ap", "aprod", "aweb", "app", "m")
	_, err = f.db.Exec(string(down))
	require.ErrorContains(t, err, "refusing to drop nonempty")
	f.exec(`DELETE FROM hosting_projects`)
	f.exec(`DELETE FROM hosting_placement_intervals`)
	f.exec(string(down))
	var n int
	require.NoError(t, f.db.Get(&n, `SELECT count(*) FROM pg_trigger WHERE tgname LIKE 'hosting_intervals_%'`))
	require.Zero(t, n)
}

// The machine trigger only closes. A machine that leaves its owner and comes
// back without a placement write is live again with no open interval; the
// reconciler opens it from now, uncertain, never bridging the gap.
func TestOwnerChangeBackNeedsReconciler(t *testing.T) {
	f := newFixture(t, "owner_back")
	f.stack(tenantA, "a")
	f.machine("m", tenantA)
	p := f.place(tenantA, "ap", "aprod", "aweb", "app", "m")
	f.exec(`UPDATE sandbox_instances SET instance_id='someone-else' WHERE id='m'`)
	f.exec(`UPDATE sandbox_instances SET instance_id=$1 WHERE id='m'`, tenantA)
	require.Len(t, f.intervals(p), 1)
	require.False(t, f.intervals(p)[0].Open)
	pass, err := f.service(tenantA).Reconcile(t.Context(), tenantA)
	require.NoError(t, err)
	require.Equal(t, 1, pass.Repairs)
	require.Equal(t, map[string]int{CauseReopen: 1}, pass.Causes)
	require.Zero(t, pass.Drift(), "a return of ownership is normal operation, not drift")
	got := f.intervals(p)
	require.Len(t, got, 2)
	require.False(t, got[0].Uncertain)
	require.True(t, got[1].Open)
	require.True(t, got[1].Uncertain)
	f.consistent(tenantA)
}
