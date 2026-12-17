package usage

import (
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/stretchr/testify/require"
)

func TestPGNetworkPairsAreInformationalAndScoped(t *testing.T) {
	f := newFixture(t)
	start := time.Date(2027, time.January, 4, 7, 0, 0, 0, time.UTC)
	membership := f.clock(start)
	f.machine(t, "one", "web", start)
	p, first := f.place(t, "one", "web", "before")
	membership.at = start.Add(40 * time.Second)
	_, err := f.store.Remove(t.Context(), "one", p.ID, p.ProductionID, first.ComponentID, projects.Removal{Revision: first.Revision})
	require.NoError(t, err)
	second, _ := f.place(t, "one", "web", "after")
	f.exec(t, `INSERT INTO sandbox_network_samples(tenant_id,sandbox_id,collected_at,run_start,rx,tx)
		SELECT 'legacy','web',$1::timestamptz+sec*interval '1 second',$1,rx,tx
		FROM (VALUES(0,0,0),(30,100,200),(50,900,910),(80,905,920),(90,2,3),(175,999,1000),(205,1000,1002)) r(sec,rx,tx)`, start)
	f.exec(t, `INSERT INTO sandbox_network_samples(tenant_id,sandbox_id,collected_at,run_start,rx,tx)
		VALUES('one','web',$1,$1,0,0),('one','web',$1::timestamptz+interval '10 seconds',$1,10000,10000),
		('legacy','web',$1::timestamptz+interval '20 seconds',$1::timestamptz-interval '1 second',10000,10000)`, start)
	cutoff := start.Add(210 * time.Second)
	for range 2 {
		f.sweep(t, "one", cutoff)
		f.exec(t, `UPDATE hosting_usage_allocations SET network_cursor=NULL WHERE tenant_id='one'`)
	}
	require.EqualValues(t, 106, f.total(t, "one", "network.rx"))
	require.EqualValues(t, 212, f.total(t, "one", "network.tx"))
	require.EqualValues(t, 90000, f.total(t, "one", "network.coverage"))
	require.EqualValues(t, 3, f.count(t, `SELECT count(*) FROM hosting_usage_readings WHERE tenant_id='one'`))
	r, err := f.ledger.read(reader(t, "one", "member"), "one", Query{ProjectID: second.ID}, cutoff)
	require.NoError(t, err)
	require.Contains(t, r.Gaps, "network_partial")
	require.NotContains(t, r.Gaps, "network_unavailable")
	require.Equal(t, "6", metric(t, r, "network.rx").Quantity)
	require.Equal(t, "12", metric(t, r, "network.tx").Quantity)
	require.Nil(t, metric(t, r, "network.tx").EstimateMicros)
}
