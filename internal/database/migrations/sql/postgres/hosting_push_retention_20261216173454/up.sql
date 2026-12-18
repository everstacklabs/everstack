SET LOCAL lock_timeout = '5s';

-- The release controller and activity feed use different orderings.
-- Retention walks one instance's oldest rows and checks individual runs.
CREATE INDEX hosting_push_finished_by_age ON hosting_push_runs (tenant_id, created_at, run_id)
    WHERE state IN ('failed', 'superseded', 'served');
CREATE INDEX hosting_push_events_by_age ON hosting_push_events (tenant_id, occurred_at, event_id);
CREATE INDEX hosting_push_events_by_run ON hosting_push_events (tenant_id, run_id, occurred_at DESC)
    WHERE run_id IS NOT NULL;
