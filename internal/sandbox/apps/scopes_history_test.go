package apps

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/stretchr/testify/require"
)

// backendGuest is the release guest for machines whose backend tenant is
// "backend" while instance "t" owns them, as on the cloud gateway.
type backendGuest struct{ *guest }

func (g backendGuest) InstallReleaseEnvironment(ctx context.Context, target sandbox.ReleaseTarget, content []byte) error {
	if target.TenantID != "backend" {
		return errors.New("unexpected backend tenant " + target.TenantID)
	}
	target.TenantID = "t"
	return g.guest.InstallReleaseEnvironment(ctx, target, content)
}

// TestPGPlacementHistoryFollowsRealWriters drives the Go writers that the
// interval triggers observe (Store.Place, promoteRelease, the variables save
// inside Deploy and Store.Remove) on the shipped schema, and requires that a
// reconciler pass afterwards has nothing to repair.
func TestPGPlacementHistoryFollowsRealWriters(t *testing.T) {
	const tenant = "t"
	db := migratedpg.New(t, "apps_scopes_history")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	t.Cleanup(server.Close)
	g := &guest{address: server.Listener.Addr().String(), broken: map[string]bool{}, units: map[string]bool{}}
	cipher, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("x", 32)}, "", false)
	require.NoError(t, err)
	s := &Service{DB: db, Runtime: g, Dialer: g, Transport: backendGuest{g}, Cipher: cipher, Workers: true,
		Domain: previewurl.Config{BaseDomain: "preview.test", TLSEnabled: true}}
	s.Projects = &projects.Store{Instances: projects.Instances{tenant: {}}, DB: db, Domain: s.Domain}
	// Cloud shape: the backend tenant differs from the owning instance, so
	// machine_tenant is distinguishable from the tenant.
	for _, id := range []string{"main", "replica"} {
		_, err = db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,
 desired_state,workspace_incarnation,workspace_run_id,config)
 VALUES ($1::text,$1::text,'backend',$2,'firecracker-agent','img','running','running','inc-'||$1,'run-'||$1,
 jsonb_build_object('owner_run_id','backend-'||$1))`, id, tenant)
		require.NoError(t, err)
	}
	p, err := s.Projects.Create(t.Context(), tenant, "owner", "shop", "Shop")
	require.NoError(t, err)
	admin := projectUser(t.Context(), "admin")
	history := scopes.New(db, projects.Instances{tenant: {}}, s.Projects)

	// reconciled requires a won pass with nothing to repair. On a repair it
	// prints both interval tables so the failing statement can be traced.
	reconciled := func(step string) {
		t.Helper()
		pass, err := history.Reconcile(t.Context(), tenant)
		require.NoError(t, err, step)
		require.True(t, pass.Won, step)
		if pass.Repairs != 0 {
			for _, q := range []string{
				`SELECT concat_ws(' ',placement_id,environment_id,component_id,kind,sandbox_id,incarnation,machine_tenant,
 'restricted='||restricted,'uncertain='||uncertain,'open='||(valid_until IS NULL)) FROM hosting_placement_intervals ORDER BY valid_from`,
				`SELECT concat_ws(' ',release_id,position,sandbox_id,incarnation,machine_tenant,origin_sandbox_id,
 'restricted='||restricted,'uncertain='||uncertain,'open='||(valid_until IS NULL)) FROM hosting_app_target_intervals ORDER BY valid_from`,
			} {
				var rows []string
				require.NoError(t, db.Select(&rows, q))
				t.Logf("%s:\n%s", step, strings.Join(rows, "\n"))
			}
		}
		require.Zero(t, pass.Repairs, step)
	}

	type placementRow struct {
		Tenant      string `db:"tenant_id"`
		Sandbox     string `db:"sandbox_id"`
		Incarnation string `db:"incarnation"`
		Machine     string `db:"machine_tenant"`
		Open        bool   `db:"open"`
		Restricted  bool   `db:"restricted"`
		Uncertain   bool   `db:"uncertain"`
	}
	placementIntervals := func(placement string) []placementRow {
		t.Helper()
		var out []placementRow
		require.NoError(t, db.Select(&out, `SELECT tenant_id,COALESCE(sandbox_id,'') AS sandbox_id,COALESCE(incarnation,'') AS incarnation,
 COALESCE(machine_tenant,'') AS machine_tenant,valid_until IS NULL AS open,restricted,uncertain
 FROM hosting_placement_intervals WHERE placement_id=$1 ORDER BY valid_from,valid_until NULLS LAST`, placement))
		return out
	}
	// targetTuple is the identity of a target, as the row and as the interval.
	const targetTuple = `concat_ws('|',sandbox_id,incarnation,release_id,position)`
	liveTargets := func() []string {
		t.Helper()
		var out []string
		require.NoError(t, db.Select(&out, `SELECT `+targetTuple+` FROM sandbox_app_targets ORDER BY 1`))
		return out
	}
	openTargets := func(restricted bool) []string {
		t.Helper()
		var out []string
		require.NoError(t, db.Select(&out, `SELECT `+targetTuple+` FROM hosting_app_target_intervals
 WHERE tenant_id=$1 AND valid_until IS NULL AND machine_tenant='backend' AND origin_sandbox_id='main'
 AND restricted=$2 AND NOT uncertain ORDER BY 1`, tenant, restricted))
		return out
	}

	// 1. Store.Place records one open, certain, unrestricted interval.
	placed, err := s.Projects.Place(admin, tenant, p.ID, p.ProductionID,
		projects.Placement{Revision: p.Revision, Name: "Web", Slug: "web", SandboxID: "main"})
	require.NoError(t, err)
	require.NotEmpty(t, placed.PlacementID)
	require.Equal(t, []placementRow{{tenant, "main", "inc-main", "backend", true, false, false}}, placementIntervals(placed.PlacementID))
	reconciled("after place")

	// 2. promoteRelease deletes and re-inserts the pool; the open target
	// intervals are exactly the target rows.
	req := deployment()
	req.Source.Pool = []string{"replica"}
	first, err := s.Deploy(admin, tenant, "main", req)
	require.NoError(t, err)
	require.Equal(t, first.Pending, cycle(t, s).Active)
	targets := liveTargets()
	require.Len(t, targets, 2)
	require.Equal(t, targets, openTargets(false))
	reconciled("after first promotion")

	// 3. A deploy with variables saves them and marks the pool private. The
	// marker restricts the placement and both open target intervals at once.
	req = deployment()
	req.Port = 3001 // a redeploy cannot reuse the live port
	req.Source.Pool = []string{"replica"}
	req.Variables = &VariablePatch{Set: []VariableInput{variable("DATABASE_URL", "hidden", true)}}
	second, err := s.Deploy(admin, tenant, "main", req)
	require.NoError(t, err)
	var markers []string
	require.NoError(t, db.Select(&markers, `SELECT sandbox_id||'|'||incarnation FROM sandbox_app_private_machines WHERE tenant_id=$1 ORDER BY 1`, tenant))
	require.Equal(t, []string{"main|inc-main", "replica|inc-replica"}, markers)
	require.Equal(t, []placementRow{{tenant, "main", "inc-main", "backend", true, true, false}}, placementIntervals(placed.PlacementID))
	require.Equal(t, targets, openTargets(true))
	reconciled("after variables save")

	// Promoting the release with variables closes the first pool and opens
	// the new one already restricted.
	require.Equal(t, second.Pending, cycle(t, s).Active)
	next := liveTargets()
	require.Len(t, next, 2)
	require.NotEqual(t, targets, next)
	require.Equal(t, next, openTargets(true))
	var closed int
	require.NoError(t, db.Get(&closed, `SELECT count(*) FROM hosting_app_target_intervals
 WHERE tenant_id=$1 AND release_id=$2 AND valid_until IS NOT NULL AND restricted AND NOT uncertain`, tenant, first.Pending))
	require.Equal(t, 2, closed)
	reconciled("after second promotion")

	// 4. Store.Remove deletes the component; the cascade closes the interval.
	var revision int64
	require.NoError(t, db.Get(&revision, `SELECT revision FROM hosting_projects WHERE tenant_id=$1 AND id=$2`, tenant, p.ID))
	removal := projects.Removal{Revision: revision}
	_, err = s.Projects.Remove(admin, tenant, p.ID, p.ProductionID, placed.ComponentID, removal)
	var review *projects.AutomationConflict
	if errors.As(err, &review) {
		removal.AutomationFingerprint = review.Fingerprint
		_, err = s.Projects.Remove(admin, tenant, p.ID, p.ProductionID, placed.ComponentID, removal)
	}
	require.NoError(t, err)
	var left int
	require.NoError(t, db.Get(&left, `SELECT count(*) FROM hosting_placements WHERE placement_id=$1`, placed.PlacementID))
	require.Zero(t, left)
	require.Equal(t, []placementRow{{tenant, "main", "inc-main", "backend", false, true, false}}, placementIntervals(placed.PlacementID))
	reconciled("after remove")
}
