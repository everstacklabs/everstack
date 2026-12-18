package usage

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type entry struct {
	owner
	Source    string    `json:"source_key"`
	Binding   string    `json:"binding_id"`
	Month     string    `json:"usage_month"`
	Metric    string    `json:"metric"`
	Dimension string    `json:"dimension"`
	Quantity  string    `json:"quantity"`
	Quality   string    `json:"quality"`
	Start     time.Time `json:"slice_start"`
	End       time.Time `json:"slice_end"`
	Active    bool      `json:"active"`
}

type postings struct {
	sources []string
	rows    []entry
}

func (p *postings) add(base entry, metric string, quantity int64) {
	base.Metric = metric
	base.Quantity = strconv.FormatInt(quantity, 10)
	p.rows = append(p.rows, base)
}

// Rebuild each affected source's mutable posting as the desired quantity
// minus all immutable postings. This is equivalent to adding the delta to
// the current posting, including for destinations that disappeared. Never
// round an adjustment separately or move an old row into a new project.
func (p *postings) write(ctx context.Context, tx *sqlx.Tx, tenant string, month, retained time.Time) error {
	if len(p.sources) == 0 {
		return nil
	}
	if p.rows == nil {
		p.rows = []entry{}
	}
	raw, err := json.Marshal(p.rows)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `WITH desired AS (
 SELECT * FROM jsonb_populate_recordset(NULL::hosting_usage_entries, $4::jsonb)
), closed AS (
 SELECT source_key,binding_id,usage_month,metric,dimension,project_id,environment_id,component_id,placement_id,
    kind,origin_id,origin_incarnation,sandbox_id,incarnation,sum(quantity) AS quantity,
    min(slice_start) AS slice_start,max(slice_end) AS slice_end
 FROM hosting_usage_entries
 WHERE tenant_id=$1 AND source_key=ANY($2::text[]) AND posted_month<$3 AND usage_month>=$5
 GROUP BY source_key,binding_id,usage_month,metric,dimension,project_id,environment_id,component_id,placement_id,
    kind,origin_id,origin_incarnation,sandbox_id,incarnation
), target AS (
 SELECT source_key,binding_id,usage_month,metric,dimension,project_id,environment_id,component_id,placement_id,
    kind,origin_id,origin_incarnation,sandbox_id,incarnation,
    CASE WHEN d.quality='unavailable' THEN 0 ELSE COALESCE(d.quantity,0)-COALESCE(c.quantity,0) END AS quantity,
    COALESCE(d.quality,'measured') AS quality,
    COALESCE(d.slice_start,c.slice_start) AS slice_start,COALESCE(d.slice_end,c.slice_end) AS slice_end,
    COALESCE(d.active,false) AND usage_month=$3 AS active
 FROM desired d FULL JOIN closed c USING (source_key,binding_id,usage_month,metric,dimension,project_id,environment_id,
    component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation)
 WHERE usage_month=$3 OR COALESCE(d.quantity,0)<>COALESCE(c.quantity,0)
), removed AS (
 DELETE FROM hosting_usage_entries e WHERE e.tenant_id=$1 AND e.source_key=ANY($2::text[]) AND e.posted_month=$3
 AND NOT EXISTS (SELECT 1 FROM target t WHERE (t.source_key,t.binding_id,t.usage_month,t.metric,t.dimension)
    = (e.source_key,e.binding_id,e.usage_month,e.metric,e.dimension))
)
INSERT INTO hosting_usage_entries AS e (tenant_id,posted_month,source_key,binding_id,usage_month,metric,dimension,
 project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
 quantity,quality,slice_start,slice_end,active)
SELECT $1,$3,t.* FROM target t
ON CONFLICT (tenant_id,source_key,binding_id,usage_month,metric,dimension,posted_month)
DO UPDATE SET quantity=EXCLUDED.quantity,quality=EXCLUDED.quality,slice_start=EXCLUDED.slice_start,
 slice_end=EXCLUDED.slice_end,active=EXCLUDED.active,updated_at=now()
WHERE (e.quantity,e.quality,e.slice_start,e.slice_end,e.active) IS DISTINCT FROM
      (EXCLUDED.quantity,EXCLUDED.quality,EXCLUDED.slice_start,EXCLUDED.slice_end,EXCLUDED.active)`,
		tenant, pq.Array(p.sources), month.Format(time.DateOnly), raw, retained.Format(time.DateOnly))
	return err
}
