CREATE TABLE IF NOT EXISTS workflow_state (
    tenant_id UUID NOT NULL,
    workflow_id UUID NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    value JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, workflow_id, key)
);

CREATE INDEX IF NOT EXISTS idx_workflow_state_workflow
    ON workflow_state(tenant_id, workflow_id);

-- Replace the historical ON DELETE SET NULL constraint without assuming the
-- generated constraint name. This block is safe to rerun.
SET LOCAL lock_timeout = '5s';

DO $do$
DECLARE
    constraint_name TEXT;
BEGIN
    SELECT c.conname INTO constraint_name
    FROM pg_constraint c
    JOIN pg_class t ON t.oid = c.conrelid
    JOIN pg_namespace n ON n.oid = t.relnamespace
    JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = ANY(c.conkey)
    WHERE t.relname = 'agent_triggers'
      AND n.nspname = current_schema()
      AND c.contype = 'f'
      AND a.attname = 'workflow_id'
    LIMIT 1;

    IF constraint_name IS NOT NULL THEN
        EXECUTE format('ALTER TABLE agent_triggers DROP CONSTRAINT %I', constraint_name);
    END IF;

    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint c
        JOIN pg_class t ON t.oid = c.conrelid
        JOIN pg_namespace n ON n.oid = t.relnamespace
        WHERE t.relname = 'agent_triggers'
          AND n.nspname = current_schema()
          AND c.conname = 'agent_triggers_workflow_id_fkey'
    ) THEN
        ALTER TABLE agent_triggers
            ADD CONSTRAINT agent_triggers_workflow_id_fkey
            FOREIGN KEY (workflow_id) REFERENCES workflows(id) ON DELETE CASCADE;
    END IF;
END
$do$;

-- Tenant isolation policy, installed dormant to match
-- rls_tenant_isolation_20260507141542.
DO $do$
BEGIN
    IF to_regclass('workflow_state') IS NULL THEN
        RETURN;
    END IF;
    IF to_regclass('everstack.tenant_matches') IS NULL
       AND NOT EXISTS (
           SELECT 1 FROM pg_proc p
           JOIN pg_namespace n ON n.oid = p.pronamespace
           WHERE n.nspname = 'everstack' AND p.proname = 'tenant_matches'
       ) THEN
        RETURN;
    END IF;
    EXECUTE 'DROP POLICY IF EXISTS tenant_isolation ON workflow_state';
    EXECUTE 'CREATE POLICY tenant_isolation ON workflow_state FOR ALL '
         || 'USING (everstack.tenant_matches(tenant_id::text)) '
         || 'WITH CHECK (everstack.tenant_matches(tenant_id::text))';
END
$do$;
