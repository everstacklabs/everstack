ALTER TABLE function_executions
    ADD COLUMN IF NOT EXISTS source VARCHAR(32);

CREATE INDEX IF NOT EXISTS idx_fn_exec_tenant_function_started
    ON function_executions (tenant_id, function_id, started_at DESC);
