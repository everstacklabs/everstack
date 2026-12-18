ALTER TABLE sandbox_instances
    DROP COLUMN IF EXISTS workspace_verified_at,
    DROP COLUMN IF EXISTS sleep_reason;
