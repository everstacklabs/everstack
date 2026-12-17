package usage

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Both the origin and the actual guest are needed to authorize a row.
// These opaque IDs stay internal to the ledger.
type owner struct {
	Project     string `db:"project_id" json:"project_id"`
	Environment string `db:"environment_id" json:"environment_id"`
	Component   string `db:"component_id" json:"component_id"`
	Placement   string `db:"placement_id" json:"placement_id"`
	Kind        string `json:"kind"`
	Origin      string `db:"origin_id" json:"origin_id"`
	OriginInc   string `db:"origin_incarnation" json:"origin_incarnation"`
	Machine     string `db:"sandbox_id" json:"sandbox_id"`
	Inc         string `db:"incarnation" json:"incarnation"`
}

type member struct {
	owner
	Meter string `db:"meter_tenant_id" json:"meter_tenant_id"`
	Role  string
}

type binding struct {
	member
	ID        string    `db:"binding_id" json:"binding_id"`
	From      time.Time `db:"valid_from" json:"valid_from"`
	Through   time.Time `db:"verified_through" json:"verified_through"`
	Uncertain bool
	Open      bool
}

// Match the committed pool, not the release under construction. Position
// zero is always the origin, even when no app or target exists. The release
// must belong to this app and both machines to the effective instance.
const liveMembers = `WITH origins AS (
 SELECT h.project_id,h.environment_id,h.component_id,h.placement_id::text,
   CASE WHEN a.label LIKE 'worker-%' THEN 'worker' WHEN a.label IS NOT NULL THEN 'app' ELSE h.kind END AS kind,
   s.id AS origin_id,s.workspace_incarnation AS origin_incarnation,s.tenant_id AS meter_tenant_id,r.id AS release_id
 FROM hosting_placements h
 JOIN hosting_environments e ON e.tenant_id=h.tenant_id AND e.project_id=h.project_id AND e.id=h.environment_id AND e.kind='production'
 JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation
   AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.destroyed_at IS NULL AND s.tenant_id<>''
 LEFT JOIN sandbox_apps a ON a.tenant_id=$1 AND a.sandbox_id=s.id AND a.incarnation=s.workspace_incarnation
 LEFT JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.active_release AND r.state='live'
 WHERE h.tenant_id=$1
), members AS (
 SELECT project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,
   origin_id AS sandbox_id,origin_incarnation AS incarnation,meter_tenant_id,'origin' AS role FROM origins
 UNION ALL
 SELECT o.project_id,o.environment_id,o.component_id,o.placement_id,o.kind,o.origin_id,o.origin_incarnation,
   s.id,s.workspace_incarnation,s.tenant_id,'replica'
 FROM origins o JOIN sandbox_app_targets t ON t.release_id=o.release_id AND t.position>0 AND t.sandbox_id<>o.origin_id
 JOIN sandbox_instances s ON s.id=t.sandbox_id AND s.workspace_incarnation=t.incarnation
   AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.destroyed_at IS NULL AND s.tenant_id<>''
) `

const bindingSelect = `SELECT binding_id::text,project_id,environment_id,component_id,placement_id::text,kind,
 origin_id,origin_incarnation,sandbox_id,incarnation,meter_tenant_id,role,valid_from,verified_through,uncertain,
 valid_until IS NULL AS open FROM hosting_usage_bindings WHERE tenant_id=$1 `

// ChangeTx runs inside the project writer's observer savepoint. It acquires
// no deployment, app, machine or settlement lock. Keep contention with the
// independent worker short and restore the writer's setting on success.
func (l *Ledger) ChangeTx(ctx context.Context, tx *sqlx.Tx, at time.Time, c projects.MembershipChange) (err error) {
	if !l.enabled(c.Tenant) {
		return nil
	}
	if tx == nil || c.Project == "" || at.IsZero() {
		return projects.ErrInvalid
	}
	var prior string
	if err = tx.GetContext(ctx, &prior, "SHOW lock_timeout"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='100ms'"); err != nil {
		return err
	}
	defer func() {
		if err == nil {
			_, err = tx.ExecContext(ctx, `SELECT set_config('lock_timeout',$1,true)`, prior)
		}
		if err != nil {
			l.failures.Add(1)
		}
	}()
	var live []member
	var old []binding
	switch c.Kind {
	case projects.MembershipProjectDeleted, projects.MembershipEnvironmentRetired:
		if c.Kind == projects.MembershipEnvironmentRetired && c.Environment == "" {
			return projects.ErrInvalid
		}
		err = tx.SelectContext(ctx, &old, bindingSelect+`AND valid_until IS NULL AND project_id=$2
			AND ($3='' OR environment_id=$3) ORDER BY sandbox_id`, c.Tenant, c.Project, c.Environment)
	case projects.MembershipPlaced, projects.MembershipPromoted, projects.MembershipUnpublished,
		projects.MembershipRemoved, projects.MembershipMoved:
		if c.PlacementID == "" || c.Component == "" || c.Environment == "" {
			return projects.ErrInvalid
		}
		if c.Kind != projects.MembershipRemoved && len(c.Machines) != 0 {
			err = tx.SelectContext(ctx, &live, liveMembers+`SELECT * FROM members WHERE project_id=$2
				AND environment_id=$3 AND component_id=$4 AND placement_id=$5 ORDER BY sandbox_id`,
				c.Tenant, c.Project, c.Environment, c.Component, c.PlacementID)
			if err != nil {
				return err
			}
			if len(live) != len(c.Machines) || len(live) > 8 {
				l.unverified.Add(1)
				return errors.New("unverified hosting membership")
			}
			for _, m := range live {
				if m.Origin != c.ResourceID || !slices.ContainsFunc(c.Machines, func(ref projects.MachineRef) bool {
					return m.Machine == ref.ID && m.Inc == ref.Incarnation && (m.Role == "origin") == (ref.Position == 0)
				}) {
					l.unverified.Add(1)
					return errors.New("unverified hosting guest")
				}
			}
		}
		ids := make([]string, 0, len(live))
		for _, m := range live {
			ids = append(ids, m.Machine)
		}
		err = tx.SelectContext(ctx, &old, bindingSelect+`AND valid_until IS NULL AND
			((placement_id=$2 AND project_id=$3 AND environment_id=$4 AND component_id=$5)
			 OR sandbox_id=ANY($6::text[])) ORDER BY sandbox_id`,
			c.Tenant, c.PlacementID, c.Project, c.Environment, c.Component, pq.Array(ids))
	default:
		return projects.ErrInvalid
	}
	if err != nil {
		return err
	}
	// An event can arrive before the first sweep after a gate change. It
	// must not bridge old unobserved time even for the same placement.
	ids, err := reconcileBindings(ctx, tx, c.Tenant, at, old, live, true, at.Add(-maxSilence))
	if err != nil {
		return err
	}
	// Also retain an open allocation at removal. The guest may disappear
	// before the next worker pass and the meter alone cannot prove its owner.
	return captureOpen(ctx, tx, c.Tenant, at, ids)
}

// scanMembers walks both current placements and orphaned open bindings.
// A persisted keyset cursor prevents a full first page from starving later
// machines. A missed callback never backfills from today's inventory.
func scanMembers(ctx context.Context, tx *sqlx.Tx, tenant, after string, at, resume time.Time) (string, error) {
	var ids []string
	err := tx.SelectContext(ctx, &ids, liveMembers+`, candidates AS (
		SELECT sandbox_id FROM members WHERE sandbox_id>$2
		UNION SELECT sandbox_id FROM hosting_usage_bindings WHERE tenant_id=$1 AND valid_until IS NULL AND sandbox_id>$2)
		SELECT sandbox_id FROM candidates ORDER BY sandbox_id LIMIT $3`, tenant, after, pageSize+1)
	if err != nil || len(ids) == 0 {
		return "", err
	}
	cursor := ""
	if len(ids) > pageSize {
		ids = ids[:pageSize]
		cursor = ids[pageSize-1]
	}
	var live []member
	if err = tx.SelectContext(ctx, &live, liveMembers+`SELECT * FROM members WHERE sandbox_id=ANY($2::text[]) ORDER BY sandbox_id`, tenant, pq.Array(ids)); err != nil {
		return "", err
	}
	var old []binding
	if err = tx.SelectContext(ctx, &old, bindingSelect+`AND valid_until IS NULL AND sandbox_id=ANY($2::text[]) ORDER BY sandbox_id`, tenant, pq.Array(ids)); err != nil {
		return "", err
	}
	if !resume.IsZero() {
		// A hook can already have created a fresh binding just before
		// the worker resumes. Preserve that proven portion of the run.
		resume = resume.Add(-maxSilence)
	}
	if _, err = reconcileBindings(ctx, tx, tenant, at, old, live, false, resume); err != nil {
		return "", err
	}
	return cursor, captureOpen(ctx, tx, tenant, at, ids)
}

func reconcileBindings(ctx context.Context, tx *sqlx.Tx, tenant string, at time.Time, old []binding, live []member, event bool, resume time.Time) ([]string, error) {
	current := make(map[string]member, len(live))
	var ids, unchanged []string
	for _, m := range live {
		if _, duplicate := current[m.Machine]; duplicate {
			// An inconsistent pool must never credit two services for one guest.
			current[m.Machine] = member{}
			continue
		}
		current[m.Machine] = m
		ids = append(ids, m.Machine)
	}
	for _, b := range old {
		ids = append(ids, b.Machine)
		next := current[b.Machine]
		if b.member == next && !b.Through.Before(resume) {
			unchanged = append(unchanged, b.ID)
			delete(current, b.Machine)
			continue
		}
		stop := b.Through
		// The first deployment may classify a placed sandbox as an app
		// before promotion. Its placement and physical owner never changed.
		reclassified := b.member
		reclassified.Kind = next.Kind
		proven := !b.Through.Before(resume) && (reclassified == next ||
			event && (next.Machine == "" || (b.Inc == next.Inc && b.Meter == next.Meter)))
		if proven {
			stop = at
		}
		// A transaction which waited for another grouping edit can have an
		// older transaction_timestamp. Never create a negative interval.
		if !stop.After(b.From) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM hosting_usage_bindings WHERE tenant_id=$1 AND binding_id=$2 AND valid_until IS NULL`, tenant, b.ID); err != nil {
				return nil, err
			}
		} else if _, err := tx.ExecContext(ctx, `UPDATE hosting_usage_bindings SET valid_until=$3,verified_through=$3,uncertain=$4
			WHERE tenant_id=$1 AND binding_id=$2 AND valid_until IS NULL`, tenant, b.ID, stop, !proven); err != nil {
			return nil, err
		}
	}
	if len(unchanged) > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE hosting_usage_bindings SET verified_through=$3
			WHERE tenant_id=$1 AND binding_id=ANY($2::uuid[]) AND valid_until IS NULL AND verified_through<$3`, tenant, pq.Array(unchanged), at); err != nil {
			return nil, err
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for _, id := range ids {
		m := current[id]
		if m.Machine == "" {
			continue
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO hosting_usage_bindings(tenant_id,project_id,environment_id,component_id,placement_id,
			kind,role,origin_id,origin_incarnation,sandbox_id,incarnation,meter_tenant_id,valid_from,verified_through)
			SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,boundary,boundary FROM (
				SELECT GREATEST($13::timestamptz,max(valid_until)) AS boundary FROM hosting_usage_bindings
				WHERE tenant_id=$1 AND sandbox_id=$10 AND incarnation=$11) previous`,
			tenant, m.Project, m.Environment, m.Component, m.Placement, m.Kind, m.Role, m.Origin, m.OriginInc, m.Machine, m.Inc, m.Meter, at)
		if err != nil {
			return nil, err
		}
	}
	return ids, nil
}
