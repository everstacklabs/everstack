SET LOCAL lock_timeout = '5s';

-- Scoped Activity reads one machine's or one database's rows (plan 4.9,
-- migration 3). hosting_activity is small (one row per placement change,
-- release or variable change, kept per project retention), so a plain
-- index build inside the migration transaction is brief.
CREATE INDEX IF NOT EXISTS hosting_activity_by_sandbox
    ON hosting_activity (tenant_id, sandbox_id, occurred_at DESC)
    WHERE sandbox_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS hosting_activity_by_service
    ON hosting_activity (tenant_id, service_id, occurred_at DESC)
    WHERE service_id IS NOT NULL;
