package usage

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Measure interface counters only. These tenant-controlled counters never
// establish billable internet egress. Purge can drop the tail at any time,
// so report the covered milliseconds and mark this view as partial.
//
// Each pass keeps the last sample as the next baseline, bounded by the
// source's 25-hour retention. Both samples must prove the same run and
// binding. Resets, long gaps and moves discard the pair. The later sample
// determines its UTC day. Never add the meter's terminal counters.
func processNetwork(ctx context.Context, tx *sqlx.Tx, tenant string, at time.Time, ids []string) (bool, error) {
	var more bool
	err := tx.GetContext(ctx, &more, networkSQL, tenant, pq.Array(ids), at, monthStart(at).Format(time.DateOnly))
	return more, err
}

const networkSQL = `WITH samples AS MATERIALIZED (
 SELECT a.allocation_id,a.sandbox_id,a.incarnation,a.meter_tenant_id,n.*,
   lag(n.collected_at) OVER w AS prev,
   n.rx::numeric-lag(n.rx) OVER w AS received,n.tx::numeric-lag(n.tx) OVER w AS sent
 FROM hosting_usage_allocations a
 CROSS JOIN LATERAL (
  SELECT collected_at,rx,tx FROM sandbox_network_samples
  WHERE tenant_id=a.meter_tenant_id AND sandbox_id=a.sandbox_id AND run_start=a.period_start
    AND collected_at>=GREATEST(a.period_start,a.network_cursor,$3::timestamptz-interval '25 hours')
    AND collected_at<LEAST($3::timestamptz,a.verified_through,a.period_end)
  ORDER BY collected_at LIMIT 201
 ) n
 WHERE a.tenant_id=$1 AND a.allocation_id=ANY($2::uuid[]) AND a.basis='sandbox'
 WINDOW w AS (PARTITION BY a.allocation_id ORDER BY n.collected_at)
), checkpoint AS (
 SELECT allocation_id,max(collected_at) AS last_sample,count(*)>=201 AS pending
 FROM samples GROUP BY allocation_id
), advanced AS (
 UPDATE hosting_usage_allocations a SET network_cursor=c.last_sample,
   next_check=CASE WHEN c.pending THEN $3 ELSE a.next_check END
 FROM checkpoint c WHERE a.tenant_id=$1 AND a.allocation_id=c.allocation_id
   AND (a.network_cursor IS NULL OR a.network_cursor<c.last_sample)
), pairs AS MATERIALIZED (
 SELECT s.allocation_id::text AS source_key,b.binding_id,b.project_id,b.environment_id,b.component_id,
   b.placement_id,b.kind,b.origin_id,b.origin_incarnation,s.sandbox_id,s.incarnation,
   s.prev,s.collected_at,s.received,s.sent,
   floor(extract(epoch FROM s.collected_at-s.prev)*1000)::bigint AS covered_ms
 FROM samples s JOIN hosting_usage_bindings b ON b.tenant_id=$1 AND b.sandbox_id=s.sandbox_id
   AND b.incarnation=s.incarnation AND b.meter_tenant_id=s.meter_tenant_id
   AND b.valid_from<=s.prev AND s.collected_at<b.verified_through
 WHERE s.received BETWEEN 0 AND s.rx AND s.sent BETWEEN 0 AND s.tx
   AND s.collected_at-s.prev BETWEEN interval '1 second' AND interval '75 seconds'
), accepted AS (
 INSERT INTO hosting_usage_readings(tenant_id,kind,source_key,generation,sampled_at,value,sent_bytes,
    covered_ms,destinations,quality,processed_at)
 SELECT $1,'network',source_key,binding_id::text,collected_at,received,sent,covered_ms,
    jsonb_build_array(jsonb_build_object('binding_id',binding_id,'weight',1)),'measured',$3 FROM pairs
 ON CONFLICT DO NOTHING RETURNING source_key,generation,sampled_at
), daily AS (
 SELECT 'n:'||p.source_key||':'||to_char(collected_at AT TIME ZONE 'UTC','YYYY-MM-DD') AS source,
    date_trunc('month',collected_at AT TIME ZONE 'UTC')::date AS usage_month,
    p.binding_id,p.project_id,p.environment_id,p.component_id,p.placement_id,p.kind,p.origin_id,
    p.origin_incarnation,p.sandbox_id,p.incarnation,min(prev) AS first_at,max(collected_at) AS last_at,
    sum(received) AS rx,sum(sent) AS tx,sum(covered_ms) AS ms
 FROM pairs p JOIN accepted a ON p.source_key=a.source_key AND p.binding_id::text=a.generation AND p.collected_at=a.sampled_at
 GROUP BY 1,2,3,4,5,6,7,8,9,10,11,12
), posted AS (
 INSERT INTO hosting_usage_entries AS e(tenant_id,posted_month,usage_month,source_key,binding_id,metric,dimension,
    project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
    quantity,quality,slice_start,slice_end)
 SELECT $1,$4,d.usage_month,d.source,d.binding_id,v.metric,'',d.project_id,d.environment_id,d.component_id,
    d.placement_id,d.kind,d.origin_id,d.origin_incarnation,d.sandbox_id,d.incarnation,v.quantity,'partial',d.first_at,d.last_at
 FROM daily d CROSS JOIN LATERAL (VALUES ('network.rx',d.rx),('network.tx',d.tx),('network.coverage',d.ms)) v(metric,quantity)
 ON CONFLICT (tenant_id,source_key,binding_id,usage_month,metric,dimension,posted_month)
 DO UPDATE SET quantity=e.quantity+EXCLUDED.quantity,slice_start=LEAST(e.slice_start,EXCLUDED.slice_start),
    slice_end=GREATEST(e.slice_end,EXCLUDED.slice_end),updated_at=now()
)
SELECT EXISTS(SELECT FROM checkpoint WHERE pending)`
