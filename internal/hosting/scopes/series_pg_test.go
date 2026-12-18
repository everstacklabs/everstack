package scopes

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type seriesRow struct {
	Tenant   string    `db:"tenant_id"`
	Kind     string    `db:"kind"`
	Resource string    `db:"resource_id"`
	Metric   string    `db:"metric"`
	Bucket   time.Time `db:"bucket"`
	Value    float64   `db:"value"`
}

func (f *fixture) series() []seriesRow {
	f.t.Helper()
	var out []seriesRow
	require.NoError(f.t, f.db.Select(&out, `SELECT tenant_id,kind,resource_id,metric,bucket,value FROM hosting_resource_series
 ORDER BY tenant_id,kind,resource_id,metric,bucket`))
	return out
}

// expected recomputes the series straight from the sources over [from, now).
func (f *fixture) expectedSeries(from time.Time) []seriesRow {
	f.t.Helper()
	var out []seriesRow
	require.NoError(f.t, f.db.Select(&out, `SELECT * FROM (
 SELECT r.tenant_id,h.kind,COALESCE(h.sandbox_id,h.service_id)::text AS resource_id,m.metric,
  date_bin('15 minutes',r.minute,TIMESTAMPTZ '2000-01-01 00:00:00+00') AS bucket,
  sum(CASE m.metric WHEN 'requests' THEN r.requests ELSE r.failed_requests END)::float8 AS value
 FROM hosting_request_minutes r JOIN hosting_placements h ON h.tenant_id=r.tenant_id AND h.placement_id=r.placement_id
 CROSS JOIN (VALUES ('requests'),('failed_requests')) m(metric)
 WHERE r.minute>=$1 GROUP BY 1,2,3,4,5
 UNION ALL
 SELECT e.tenant_id::text,'function',e.function_id::text,m.metric,
  date_bin('15 minutes',e.created_at,TIMESTAMPTZ '2000-01-01 00:00:00+00'),
  (CASE m.metric WHEN 'calls' THEN count(*) ELSE count(*) FILTER (WHERE e.completed_at IS NOT NULL AND NOT e.success) END)::float8
 FROM function_executions e CROSS JOIN (VALUES ('calls'),('failed_calls')) m(metric)
 WHERE e.created_at>=$1 GROUP BY 1,2,3,4,5
) x ORDER BY tenant_id,kind,resource_id,metric,bucket`, from))
	return out
}

func (f *fixture) requests(tenant, placement string, at time.Time, n, failed int) {
	f.exec(`INSERT INTO hosting_request_minutes(tenant_id,placement_id,minute,replica_id,requests,failed_requests,histogram)
 VALUES($1,$2,date_trunc('minute',$3::timestamptz),$4,$5,$6,'{}')`, tenant, placement, at, uuid.NewString(), n, failed)
}

func (f *fixture) function(tenant string) string {
	f.t.Helper()
	id := uuid.NewString()
	f.exec(`INSERT INTO functions(id,tenant_id,name,mode) VALUES($1,$2,$3,'isolated')`, id, tenant, "fn-"+id[:8])
	return id
}

func (f *fixture) call(tenant, function string, at time.Time, done, ok bool) {
	completed := any(nil)
	if done {
		completed = at
	}
	f.exec(`INSERT INTO function_executions(function_id,request_id,tenant_id,mode,started_at,completed_at,success,created_at)
 VALUES($1,$2,$3,'isolated',$4,$5,$6,$4)`, function, uuid.NewString(), tenant, at, completed, ok)
}

func (f *fixture) watermark(tenant, source string, through time.Time) {
	f.exec(`UPDATE hosting_series_watermarks SET through=$3 WHERE tenant_id=$1 AND source=$2`, tenant, source, through)
}

// Test 15: idempotent re-runs, repair after a 30 minute gap, a gap over two
// hours left as a gap. Function series are written only under the uuid
// instance id that function_executions carries.
func TestRollup(t *testing.T) {
	f := newFixture(t, "rollup")
	f.stack(tenantA, "a")
	f.stack(tenantB, "b")
	f.machine("web", tenantA)
	f.machine("other", tenantB)
	pa := f.place(tenantA, "ap", "aprod", "aweb", "app", "web")
	pb := f.place(tenantB, "bp", "bprod", "bweb", "app", "other")
	var now time.Time
	require.NoError(t, f.db.Get(&now, `SELECT now()`))
	floor := ceilBucket(now.Add(-seriesWindow))
	for _, ago := range []time.Duration{100, 70, 50, 20, 5} {
		f.requests(tenantA, pa, now.Add(-ago*time.Minute), 10, 2)
		f.requests(tenantB, pb, now.Add(-ago*time.Minute), 7, 1)
	}
	fa, fb := f.function(tenantA), f.function(tenantB)
	f.call(tenantA, fa, now.Add(-40*time.Minute), true, true)
	f.call(tenantA, fa, now.Add(-40*time.Minute), true, false)
	f.call(tenantA, fa, now.Add(-3*time.Minute), false, false)
	f.call(tenantB, fb, now.Add(-40*time.Minute), true, false)

	svc := f.service(tenantA)
	require.NoError(t, svc.Rollup(t.Context(), tenantA))
	got := f.series()
	want := f.expectedSeries(floor)
	var wantA []seriesRow
	for _, r := range want {
		if r.Tenant == tenantA {
			wantA = append(wantA, r)
		}
	}
	require.NotEmpty(t, wantA)
	require.Equal(t, wantA, got, "only tenant A, matching the sources")
	for _, r := range got {
		require.NotEqual(t, fb, r.Resource)
		require.NotEqual(t, "other", r.Resource)
	}

	// Idempotent.
	require.NoError(t, svc.Rollup(t.Context(), tenantA))
	require.Equal(t, got, f.series())

	// A 30 minute outage: new rows land while the worker is away and the
	// watermark is 30 minutes behind. The next pass repairs them.
	f.requests(tenantA, pa, now.Add(-28*time.Minute), 3, 0)
	f.requests(tenantA, pa, now.Add(-12*time.Minute), 4, 4)
	f.call(tenantA, fa, now.Add(-25*time.Minute), true, true)
	f.watermark(tenantA, "request_minutes", floorBucket(now).Add(-30*time.Minute))
	f.watermark(tenantA, "function_executions", floorBucket(now).Add(-30*time.Minute))
	require.NoError(t, svc.Rollup(t.Context(), tenantA))
	wantA = wantA[:0]
	for _, r := range f.expectedSeries(floor) {
		if r.Tenant == tenantA {
			wantA = append(wantA, r)
		}
	}
	require.Equal(t, wantA, f.series())

	// A gap over two hours stays a gap: rows older than the window are
	// never counted, and no zero is written for the missing buckets.
	f.exec(`DELETE FROM hosting_resource_series`)
	f.requests(tenantA, pa, now.Add(-3*time.Hour), 99, 0)
	f.watermark(tenantA, "request_minutes", now.Add(-4*time.Hour))
	f.watermark(tenantA, "function_executions", now.Add(-4*time.Hour))
	require.NoError(t, svc.Rollup(t.Context(), tenantA))
	for _, r := range f.series() {
		require.False(t, r.Bucket.Before(floor), "bucket %s is before the window", r.Bucket)
	}
	require.Equal(t, wantA, f.series())
	var zeros int
	require.NoError(t, f.db.Get(&zeros, `SELECT count(*) FROM hosting_resource_series WHERE value=0 AND metric IN ('requests','calls')`))
	require.Zero(t, zeros)

	// Tenant B is not in the scopes set and gets nothing.
	require.NoError(t, svc.Rollup(t.Context(), tenantB))
	var other int
	require.NoError(t, f.db.Get(&other, `SELECT count(*) FROM hosting_resource_series WHERE tenant_id=$1`, tenantB))
	require.Zero(t, other)
}

// Code review F1: removing a resource and placing it again cascades the old
// placement's minutes away. A recount of the same bucket must not shrink
// what an earlier pass stored.
func TestRollupKeepsCountsAcrossRemoveAndPlace(t *testing.T) {
	f := newFixture(t, "rollup_replace")
	f.stack(tenantA, "a")
	f.machine("web-1", tenantA)
	p := f.place(tenantA, "ap", "aprod", "aweb", "app", "web-1")
	var now time.Time
	require.NoError(t, f.db.Get(&now, `SELECT now()`))
	bucket := floorBucket(now).Add(-30 * time.Minute)
	f.requests(tenantA, p, bucket.Add(time.Minute), 100, 4)
	svc := f.service(tenantA)
	require.NoError(t, svc.Rollup(t.Context(), tenantA))
	value := func(metric string) float64 {
		var v float64
		require.NoError(t, f.db.Get(&v, `SELECT value FROM hosting_resource_series
 WHERE tenant_id=$1 AND kind='app' AND resource_id='web-1' AND metric=$2 AND bucket=$3`, tenantA, metric, bucket))
		return v
	}
	require.Equal(t, 100.0, value("requests"))

	// RemoveTx deletes the component; the placement and its minutes cascade.
	f.exec(`DELETE FROM hosting_components WHERE tenant_id=$1 AND id='aweb'`, tenantA)
	f.component(tenantA, "ap", "aweb", "app", "web")
	p2 := f.place(tenantA, "ap", "aprod", "aweb", "app", "web-1")
	require.NotEqual(t, p, p2)
	f.requests(tenantA, p2, bucket.Add(2*time.Minute), 20, 1)
	f.watermark(tenantA, "request_minutes", bucket.Add(-15*time.Minute))
	require.NoError(t, svc.Rollup(t.Context(), tenantA))
	require.Equal(t, 100.0, value("requests"), "a recount never shrinks a stored bucket")
	require.Equal(t, 4.0, value("failed_requests"))

	// Counts above the stored value still land.
	f.requests(tenantA, p2, bucket.Add(3*time.Minute), 200, 0)
	f.watermark(tenantA, "request_minutes", bucket.Add(-15*time.Minute))
	require.NoError(t, svc.Rollup(t.Context(), tenantA))
	require.Equal(t, 220.0, value("requests"))
}

func TestRollupRange(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 7, 30, 0, time.UTC)
	from, to, next := rollupRange(time.Date(2026, 12, 18, 9, 45, 0, 0, time.UTC), now)
	require.Equal(t, time.Date(2026, 12, 18, 9, 45, 0, 0, time.UTC), from)
	require.Equal(t, now, to)
	require.Equal(t, time.Date(2026, 12, 18, 9, 45, 0, 0, time.UTC), next)
	// Older than two hours: start at the first bucket wholly inside.
	from, _, _ = rollupRange(time.Unix(0, 0), now)
	require.Equal(t, time.Date(2026, 12, 18, 8, 15, 0, 0, time.UTC), from)
}
