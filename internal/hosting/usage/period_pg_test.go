package usage

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestPGColdStartAndUnobservedGap(t *testing.T) {
	f := newFixture(t)
	at := time.Date(2027, time.March, 14, 6, 59, 0, 0, time.UTC)
	f.store.Membership = nil
	f.machine(t, "one", "existing", at.Add(-90*24*time.Hour))
	p, _ := f.place(t, "one", "existing", "existing")
	f.sweep(t, "one", at)
	require.Zero(t, f.total(t, "one", "compute"), "never backfill a running guest from the current placement")
	f.sweep(t, "one", at.Add(time.Minute))
	f.sweep(t, "one", at.Add(2*time.Hour))
	f.sweep(t, "one", at.Add(2*time.Hour+time.Minute))
	require.EqualValues(t, 120, f.total(t, "one", "compute"))
	require.EqualValues(t, 2, f.count(t, `SELECT count(*) FROM hosting_usage_bindings WHERE tenant_id='one'`))
	r, err := f.ledger.read(reader(t, "one", "member"), "one", Query{ProjectID: p.ID}, at)
	require.NoError(t, err)
	require.Contains(t, r.Gaps, "collection_interrupted")
	require.Contains(t, r.Gaps, "membership_gap")
	require.Equal(t, "partial", metric(t, r, "compute").Quality)
	// A missed removal is clipped at the last observation, never at discovery.
	_, err = f.db.Exec(`DELETE FROM hosting_placements WHERE tenant_id='one' AND project_id=$1`, p.ID)
	require.NoError(t, err)
	f.sweep(t, "one", at.Add(2*time.Hour+2*time.Minute))
	require.EqualValues(t, 120, f.total(t, "one", "compute"))
}

func TestPGRetentionKeepsLiveProofAndOtherTenant(t *testing.T) {
	f := newFixture(t)
	retained := time.Date(2027, time.May, 1, 0, 0, 0, 0, time.UTC)
	now := retained.AddDate(1, 0, 0)
	before := retained.Add(-time.Minute)
	f.clock(before)
	for _, id := range []string{"one", "two"} {
		f.machine(t, id, id, before)
		f.place(t, id, id, id)
		f.sweep(t, id, before.Add(30*time.Second))
		f.sweep(t, id, retained.Add(10*time.Second))
		f.exec(t, `INSERT INTO hosting_usage_readings(tenant_id,kind,source_key,generation,sampled_at,quality,processed_at) VALUES
			($1,'network','recent','1',$2,'partial',$2),($1,'network','old','1',$3,'partial',$3)`,
			id, now.Add(-47*time.Hour), now.Add(-49*time.Hour))
	}
	f.ledger.ObserveAllocation(sandbox.AllocationProof{InstanceID: "one", MeterTenantID: "legacy", SandboxID: "one",
		Incarnation: "inc-one", Start: before, End: before.Add(time.Second)})
	f.sweep(t, "one", now)
	require.EqualValues(t, 1, f.ledger.Stats().ExpiredProofs)
	require.EqualValues(t, 1, f.ledger.Stats().InterruptedScans)
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_allocations WHERE tenant_id='one' AND period_start=$1`, before))
	require.EqualValues(t, 10, f.total(t, "one", "compute"))
	require.EqualValues(t, 70, f.total(t, "two", "compute"))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_readings WHERE tenant_id='one' AND source_key='recent'`))
	require.EqualValues(t, 0, f.count(t, `SELECT count(*) FROM hosting_usage_readings WHERE tenant_id='one' AND source_key='old'`))
	require.EqualValues(t, 2, f.count(t, `SELECT count(*) FROM hosting_usage_readings WHERE tenant_id='two'`))
	require.EqualValues(t, 0, f.count(t, `SELECT count(*) FROM hosting_usage_periods WHERE tenant_id='one' AND month<$1`, retained.Format(time.DateOnly)))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_usage_periods WHERE tenant_id='two' AND month<$1`, retained.Format(time.DateOnly)))
	require.EqualValues(t, 1, f.count(t, `SELECT count(*) FROM hosting_price_revisions`))
}

func TestPGMembershipEventBeforeWorkerResume(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2027, time.January, 22, 0, 0, 0, 0, time.UTC)
	hook := f.clock(start)
	f.machine(t, "one", "old", start)
	p, placement := f.place(t, "one", "old", "old-home")
	f.sweep(t, "one", start.Add(time.Minute))
	hook.at = start.Add(2 * time.Hour)
	_, err := f.store.Remove(t.Context(), "one", p.ID, p.ProductionID, placement.ComponentID,
		projects.Removal{Revision: placement.Revision})
	require.NoError(t, err)
	f.place(t, "one", "old", "new-home")
	f.sweep(t, "one", hook.at.Add(time.Second))
	f.sweep(t, "one", hook.at.Add(11*time.Second))
	require.EqualValues(t, 60, f.count(t, `SELECT sum(quantity) FROM hosting_usage_entries WHERE tenant_id='one'
		AND project_id=$1 AND metric='compute'`, p.ID))
	require.EqualValues(t, 71, f.total(t, "one", "compute"))
}
