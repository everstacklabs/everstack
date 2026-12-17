package usage

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// planRows sums the rows a plan read and then threw away.
func planRows(node map[string]any) (removed float64, seq bool) {
	for _, key := range []string{"Rows Removed by Filter", "Rows Removed by Index Recheck"} {
		if n, ok := node[key].(float64); ok {
			removed += n
		}
	}
	seq = node["Node Type"] == "Seq Scan"
	children, _ := node["Plans"].([]any)
	for _, child := range children {
		r, s := planRows(child.(map[string]any))
		removed += r
		seq = seq || s
	}
	return removed, seq
}

// Every sweep runs the cleanup. With 20,000 allocations inside retention
// and nothing to remove, it must reach the rows to remove through the
// expiry index instead of reading every allocation of the tenant.
func TestPGAllocationCleanupUsesItsIndex(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2027, time.April, 10, 12, 0, 0, 0, time.UTC)
	retained := now.AddDate(-1, 0, 0)
	f.exec(t, `INSERT INTO hosting_usage_allocations(tenant_id,meter_tenant_id,sandbox_id,incarnation,period_start,
		machine_class,period_end,observed_at,verified_through,next_check)
		SELECT 'one','legacy','m-'||(g%500),'inc',$1::timestamptz-g*interval '10 minutes','small',
		CASE WHEN g<=200 THEN NULL ELSE $1::timestamptz-g*interval '10 minutes'+interval '5 minutes' END,
		$1,$1,$1 FROM generate_series(1,20000) g`, now)
	f.exec(t, `ANALYZE hosting_usage_allocations`)
	var item expiry
	for _, e := range expiries {
		if e.table == "allocations" {
			item = e
		}
	}
	tx := f.db.MustBegin()
	defer func() { _ = tx.Rollback() }()
	var raw []byte
	// The statement the worker runs, rolled back with the transaction.
	require.NoError(t, tx.Get(&raw, `EXPLAIN (ANALYZE, FORMAT JSON) `+item.delete(), "one", item.cutoff(now, retained), pageSize))
	var plans []struct {
		Plan map[string]any `json:"Plan"`
	}
	require.NoError(t, json.Unmarshal(raw, &plans))
	removed, seq := planRows(plans[0].Plan)
	require.False(t, seq, "the cleanup must not scan the table")
	require.Less(t, removed, float64(1_000), "the cleanup read %v allocations it kept", removed)
	// The split predicate still removes exactly what the old one did.
	f.exec(t, `UPDATE hosting_usage_allocations SET verified_through=$1 WHERE sandbox_id='m-7' AND period_end IS NULL`, retained.Add(-time.Hour))
	f.exec(t, `UPDATE hosting_usage_allocations SET period_start=period_start-interval '2 years',
		period_end=period_end-interval '2 years' WHERE sandbox_id='m-9' AND period_end IS NOT NULL`)
	want := f.count(t, `SELECT count(*) FROM hosting_usage_allocations WHERE tenant_id='one' AND COALESCE(period_end,verified_through)<$1`, retained)
	require.Positive(t, want)
	got := f.count(t, `SELECT count(*) FROM hosting_usage_allocations WHERE tenant_id=$1 AND `+item.condition, "one", retained)
	require.Equal(t, want, got)
}
