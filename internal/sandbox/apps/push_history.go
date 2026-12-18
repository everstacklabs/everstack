package apps

import (
	"context"
	"time"
)

const pushHistoryBatch = 1024

// Live and retired releases can be rolled back. Keep any additional serving
// pointer and the pending controller's admission record until it finishes.
const protectedPushReleases = `WITH protected AS NOT MATERIALIZED (
 SELECT l.id FROM sandbox_apps a JOIN sandbox_app_releases l ON l.app_label=a.label
 WHERE a.tenant_id=$1 AND (l.state IN ('live','retired') OR l.id IN (a.active_release,a.port_release,a.pending_release))
), `

// A run can wait on billing for longer than the retention window. Terminal
// events commit with the state change and give us the actual finish time.
// Collect all locked IDs before clearing a pointer. Streaming the deletion
// into the update could skip further locks on that same rule. Leave last_tip
// intact so the next poll cannot replay the expired run.
const prunePushRuns = protectedPushReleases + `expired AS (
 SELECT u.run_id FROM hosting_push_runs u
 JOIN hosting_push_rules r ON r.tenant_id=$1 AND r.rule_id=u.rule_id
 WHERE u.tenant_id=$1 AND u.state IN ('failed','superseded','served')
 AND u.created_at<now()-interval '30 days'
 AND NOT EXISTS (SELECT 1 FROM hosting_push_events e WHERE e.tenant_id=$1 AND e.run_id=u.run_id
                 AND e.transition=u.state AND e.occurred_at>=now()-interval '30 days')
 AND NOT EXISTS (SELECT 1 FROM protected p WHERE p.id=u.release_id)
 ORDER BY u.created_at,u.run_id LIMIT $2 FOR UPDATE OF r,u SKIP LOCKED
), removed AS (
 DELETE FROM hosting_push_runs u WHERE u.tenant_id=$1 AND u.run_id=ANY(ARRAY(SELECT run_id FROM expired))
 RETURNING u.run_id,u.rule_id
)
 UPDATE hosting_push_rules r SET desired_run_id=NULL FROM removed d
 WHERE r.tenant_id=$1 AND r.rule_id=d.rule_id AND r.desired_run_id=d.run_id`

// Early events know only the run ID. Even if a placement cascade removed
// the run, its admission still links the audit trail to the retained release.
const prunePushEvents = protectedPushReleases + `expired AS (
 SELECT e.event_id FROM hosting_push_events e
 LEFT JOIN hosting_push_runs u ON u.tenant_id=$1 AND u.run_id=e.run_id
 WHERE e.tenant_id=$1 AND e.occurred_at<now()-interval '90 days'
 AND NOT EXISTS (
   SELECT 1 FROM protected p WHERE p.id=COALESCE(e.release_id,u.release_id,(
     SELECT a.release_id FROM hosting_push_events a WHERE a.tenant_id=$1 AND a.run_id=e.run_id
     AND a.transition='admitted' ORDER BY a.occurred_at DESC LIMIT 1
   ))
 )
 ORDER BY e.occurred_at,e.event_id LIMIT $2 FOR UPDATE OF e SKIP LOCKED
)
 DELETE FROM hosting_push_events e WHERE e.tenant_id=$1 AND e.event_id=ANY(ARRAY(SELECT event_id FROM expired))`

func (s *Service) prunePushHistory(parent context.Context, db pushSession, tenant string) error {
	if !s.PushEnabled(tenant) {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, query := range []string{prunePushRuns, prunePushEvents} {
		if _, err := tx.ExecContext(ctx, query, tenant, pushHistoryBatch); err != nil {
			return err
		}
	}
	return tx.Commit()
}
