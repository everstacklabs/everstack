package recovery

import (
	"context"
	"time"

	"github.com/lib/pq"
)

// MonthUsage unions customer retention intervals per tenant and chunk. Shared
// points count once, while gaps, expired/deleted points and delayed physical GC
// cannot inflate usage. The included pool is applied continuously, not banked.
func (r *Repository) MonthUsage(ctx context.Context, s Scope, now time.Time, includedBytes int64) (Usage, int64, time.Time, error) {
	now = now.UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var row struct {
		Retained, Overage               string
		Materialized, Restored, Scanned int64
	}
	err := r.db.GetContext(ctx, &row, `WITH intervals AS (
 SELECT r.tenant_id,r.sha256,r.stored_bytes,GREATEST(c.created_at,$2) AS started_at,LEAST(c.expires_at,c.deleted_at,$3) AS ended_at
 FROM sandbox_recovery_retention_refs r JOIN sandbox_checkpoints c ON c.tenant_id=r.tenant_id AND c.id=r.checkpoint_id
 WHERE r.tenant_id=ANY($1::text[]) AND c.created_at<$3
 ), unions AS (
 SELECT tenant_id,stored_bytes,unnest(range_agg(tstzrange(started_at,ended_at,'[)'))) AS span
 FROM intervals WHERE ended_at>started_at GROUP BY tenant_id,sha256,stored_bytes
 ), periods AS (
 SELECT tenant_id,stored_bytes,lower(span) AS started_at,upper(span) AS ended_at FROM unions
 ), clipped AS (
 SELECT stored_bytes,GREATEST(started_at,$2) AS started_at,LEAST(ended_at,$3) AS ended_at
 FROM periods WHERE tenant_id=ANY($1::text[]) AND ended_at>$2 AND started_at<$3
 ), events AS (
 SELECT started_at AS at,stored_bytes::numeric AS delta FROM clipped
 UNION ALL SELECT ended_at,-stored_bytes::numeric FROM clipped
 ), totals AS (
 SELECT at,SUM(SUM(delta)) OVER(ORDER BY at) AS bytes,LEAD(at) OVER(ORDER BY at) AS until
 FROM events GROUP BY at
 ) SELECT
 (SELECT COALESCE(FLOOR(SUM(stored_bytes::numeric*GREATEST(0,EXTRACT(EPOCH FROM LEAST(ended_at,$3)-GREATEST(started_at,$2))))),0)::text FROM periods WHERE tenant_id=ANY($1::text[]) AND ended_at>$2 AND started_at<$3) AS retained,
 (SELECT COALESCE(FLOOR(SUM(GREATEST(bytes-$4::numeric,0)*EXTRACT(EPOCH FROM until-at))),0)::text FROM totals WHERE until>at) AS overage,
 (SELECT COALESCE(SUM(quantity),0) FROM sandbox_recovery_usage WHERE tenant_id=ANY($1::text[]) AND meter='materialized_bytes' AND occurred_at>=$2 AND occurred_at<$3) AS materialized,
 (SELECT COALESCE(SUM(quantity),0) FROM sandbox_recovery_usage WHERE tenant_id=ANY($1::text[]) AND meter='restored_bytes' AND occurred_at>=$2 AND occurred_at<$3) AS restored,
 (SELECT COALESCE(SUM(scanned_bytes),0) FROM sandbox_checkpoint_operations WHERE tenant_id=ANY($1::text[]) AND created_at>=$2 AND created_at<$3) AS scanned`, pq.Array(append([]string{s.TenantID}, s.Aliases...)), start, now, max(0, includedBytes))
	return Usage{RetainedByteSeconds: row.Retained, StorageOverageByteSeconds: row.Overage, MaterializedBytes: row.Materialized, RestoredBytes: row.Restored, PeriodSeconds: max(1, int64(now.Sub(start)/time.Second))}, row.Scanned, start, err
}
