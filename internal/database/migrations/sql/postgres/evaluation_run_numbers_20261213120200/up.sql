-- Stable positions within an evaluation. Removing run 5 must never turn
-- run 6 into run 5. Unfiled runs keep their existing IDs and names.
ALTER TABLE eval_runs ADD COLUMN IF NOT EXISTS run_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE eval_schedules ADD COLUMN IF NOT EXISTS last_run_number INTEGER NOT NULL DEFAULT 0;
WITH sequenced AS (
    SELECT id, tenant_id, row_number() OVER (PARTITION BY tenant_id, schedule_id ORDER BY created_at, id) AS position
    FROM eval_runs WHERE schedule_id IS NOT NULL
)
UPDATE eval_runs r SET run_number = s.position FROM sequenced s
    WHERE r.tenant_id=s.tenant_id AND r.id=s.id AND r.run_number=0;
UPDATE eval_schedules e SET last_run_number=GREATEST(e.last_run_number,s.highest)
    FROM (SELECT tenant_id,schedule_id,max(run_number) AS highest FROM eval_runs
          WHERE schedule_id IS NOT NULL GROUP BY tenant_id,schedule_id) s
    WHERE e.tenant_id=s.tenant_id AND e.id=s.schedule_id;
CREATE UNIQUE INDEX IF NOT EXISTS eval_run_number_by_definition ON eval_runs(tenant_id,schedule_id,run_number)
    WHERE schedule_id IS NOT NULL AND run_number>0;
