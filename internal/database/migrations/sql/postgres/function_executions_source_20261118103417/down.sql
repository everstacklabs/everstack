DROP INDEX IF EXISTS idx_fn_exec_tenant_function_started;

ALTER TABLE function_executions
    DROP COLUMN IF EXISTS source;
