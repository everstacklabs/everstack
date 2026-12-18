package usage

import (
	"context"
	"math/big"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Queueing, adoption and release completion are not evidence of guest work.
func (*Ledger) ReleaseQueued(context.Context, apps.ReleaseEvent)           {}
func (*Ledger) ReleaseFinished(context.Context, apps.ReleaseEvent, string) {}

func (l *Ledger) validAttempt(e apps.BuildEvent) bool {
	return l.enabled(e.Tenant) && e.Origin != "" && e.Machine != "" && e.Label != "" && e.ReleaseID != "" &&
		uuid.Validate(e.AttemptID) == nil && uuid.Validate(e.Placement) == nil
}

// Pending copies may execute real builds even though they are not committed
// pool members. Prove their incarnation against this release's frozen spec.
// Only machine IDs and the attempt time are retained.
func (l *Ledger) BuildStarted(ctx context.Context, e apps.BuildEvent) {
	if !l.validAttempt(e) {
		return
	}
	_, err := l.db.ExecContext(ctx, `INSERT INTO hosting_usage_builds(tenant_id,attempt_id,project_id,environment_id,
		component_id,placement_id,kind,release_id,origin_id,origin_incarnation,sandbox_id,incarnation,started_at)
 SELECT h.tenant_id,$2,h.project_id,h.environment_id,h.component_id,h.placement_id,
   CASE WHEN a.label LIKE 'worker-%' THEN 'worker' ELSE 'app' END,r.id,o.id,o.workspace_incarnation,s.id,s.workspace_incarnation,statement_timestamp()
 FROM hosting_placements h
 JOIN hosting_environments env ON env.tenant_id=h.tenant_id AND env.project_id=h.project_id AND env.id=h.environment_id AND env.kind='production'
 JOIN sandbox_instances o ON o.id=h.sandbox_id AND o.workspace_incarnation=h.incarnation
   AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1 AND o.destroyed_at IS NULL
 JOIN sandbox_apps a ON a.tenant_id=h.tenant_id AND a.sandbox_id=o.id AND a.incarnation=o.workspace_incarnation
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=$6 AND r.id IN (a.active_release,a.pending_release)
 JOIN sandbox_instances s ON s.id=$7 AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.destroyed_at IS NULL
 WHERE h.tenant_id=$1 AND h.placement_id=$3 AND h.sandbox_id=$4 AND a.label=$5
   AND r.spec->'Machines'->0->>'ID'=o.id AND r.spec->'Machines'->0->>'Incarnation'=o.workspace_incarnation
   AND r.spec->'Machines' @> jsonb_build_array(jsonb_build_object('ID',s.id,'Incarnation',s.workspace_incarnation))
 ON CONFLICT (tenant_id,attempt_id) DO NOTHING`, e.Tenant, e.AttemptID, e.Placement, e.Origin, e.Label, e.ReleaseID, e.Machine)
	if err != nil {
		l.failures.Add(1)
	}
}

// A replay can only finish its original attempt. Wall time spent waiting for
// an observer, the controller or a retry never extends the monotonic duration.
func (l *Ledger) BuildFinished(ctx context.Context, e apps.BuildEvent, outcome string, elapsed time.Duration) {
	if !l.validAttempt(e) || elapsed < 0 || (outcome != "succeeded" && outcome != "failed" && outcome != "canceled") {
		return
	}
	_, err := l.db.ExecContext(ctx, `UPDATE hosting_usage_builds b SET
 ended_at=started_at+$7::bigint*interval '1 microsecond',elapsed_ms=$8,outcome=$9,processed_at=NULL,
 completion_observed_at=statement_timestamp(),
 verified_end=EXISTS (SELECT 1 FROM hosting_placements h
   JOIN sandbox_instances o ON o.id=h.sandbox_id AND o.workspace_incarnation=h.incarnation
     AND COALESCE(NULLIF(o.instance_id,''),o.tenant_id)=$1
   JOIN sandbox_instances s ON s.id=b.sandbox_id AND s.workspace_incarnation=b.incarnation
     AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
   WHERE h.tenant_id=$1 AND h.placement_id=b.placement_id AND h.project_id=b.project_id
     AND h.environment_id=b.environment_id AND h.component_id=b.component_id
     AND h.sandbox_id=b.origin_id AND h.incarnation=b.origin_incarnation)
 WHERE b.tenant_id=$1 AND b.attempt_id=$2 AND b.placement_id=$3 AND b.origin_id=$4 AND b.release_id=$5
   AND b.sandbox_id=$6 AND b.ended_at IS NULL`,
		e.Tenant, e.AttemptID, e.Placement, e.Origin, e.ReleaseID, e.Machine, elapsed.Microseconds(), elapsed.Milliseconds(), outcome)
	if err != nil {
		l.failures.Add(1)
	}
}

type build struct {
	owner
	ID         string
	Start, End time.Time
	Elapsed    int64
	Verified   bool
}

// Split the monotonic duration proportionally across the observed wall-clock
// interval. Cumulative integer division makes every adjacent cut lossless.
func (b build) millis(at time.Time) int64 {
	if !at.Before(b.End) {
		return b.Elapsed
	}
	if !at.After(b.Start) {
		return 0
	}
	n := new(big.Int).Mul(big.NewInt(b.Elapsed), big.NewInt(int64(at.Sub(b.Start))))
	return n.Quo(n, big.NewInt(int64(b.End.Sub(b.Start)))).Int64()
}

func (b build) measure(p *postings, bindings []binding, retained time.Time) {
	source := "b:" + b.ID
	p.sources = append(p.sources, source)
	appendParts := func(o owner, id string, start, end time.Time, quality string) {
		o.Machine, o.Inc = b.Machine, b.Inc
		splitMonths(later(start, retained), end, func(m, from, until time.Time) {
			p.add(entry{owner: o, Source: source, Binding: id, Month: m.Format(time.DateOnly), Quality: quality,
				Start: from, End: until}, "build", b.millis(until)-b.millis(from))
		})
	}
	if b.Verified {
		// The same placement UUID survived the entire attempt. A build may
		// start and finish before the first periodic membership observation.
		appendParts(b.owner, b.ID, b.Start, b.End, "measured")
		return
	}
	// A move or removal raced the build. Credit only intervals independently
	// proven by the origin history. Do not assign time to a recycled guest.
	for _, bind := range bindings {
		if bind.Role == "origin" && bind.Origin == b.Origin && bind.OriginInc == b.OriginInc {
			o := bind.owner
			o.Kind = b.Kind
			appendParts(o, bind.ID, later(bind.From, b.Start), earlier(bind.Through, b.End), "partial")
		}
	}
}

func (l *Ledger) processBuilds(ctx context.Context, tx *sqlx.Tx, tenant string, at, retained time.Time, p *postings) (bool, error) {
	// Never infer a finish from a later release. A late real completion can
	// still repair this marker while the underlying attempt is retained.
	res, err := tx.ExecContext(ctx, `UPDATE hosting_usage_builds SET outcome='incomplete',processed_at=$2
 WHERE tenant_id=$1 AND attempt_id IN (
  SELECT attempt_id FROM hosting_usage_builds WHERE tenant_id=$1 AND outcome='running'
  AND started_at<$2::timestamptz-interval '10 minutes' ORDER BY started_at LIMIT $3)`, tenant, at, pageSize)
	if err != nil {
		return false, err
	}
	incomplete, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	l.incompleteBuilds.Add(uint64(incomplete))
	var rows []build
	err = tx.SelectContext(ctx, &rows, `SELECT attempt_id::text AS id,project_id,environment_id,component_id,
 placement_id::text,kind,origin_id,origin_incarnation,sandbox_id,incarnation,started_at AS start,ended_at AS "end",
 elapsed_ms AS elapsed,verified_end AS verified FROM hosting_usage_builds
 WHERE tenant_id=$1 AND processed_at IS NULL AND ended_at<=$2 AND completion_observed_at<=$2
   AND ended_at>=$3 ORDER BY started_at,attempt_id LIMIT $4`,
		tenant, at, retained, pageSize+1)
	if err != nil || len(rows) == 0 {
		return incomplete == pageSize, err
	}
	more := len(rows) > pageSize || incomplete == pageSize
	rows = rows[:min(pageSize, len(rows))]
	var ids, origins []string
	for _, b := range rows {
		ids = append(ids, b.ID)
		if !b.Verified {
			origins = append(origins, b.Origin)
		}
	}
	bindings, err := allocationBindings(ctx, tx, tenant, origins, retained)
	if err != nil {
		return false, err
	}
	for _, b := range rows {
		b.measure(p, bindings[b.Origin], retained)
	}
	_, err = tx.ExecContext(ctx, `UPDATE hosting_usage_builds SET processed_at=$3
		WHERE tenant_id=$1 AND attempt_id=ANY($2::uuid[])`, tenant, pq.Array(ids), at)
	return more, err
}
