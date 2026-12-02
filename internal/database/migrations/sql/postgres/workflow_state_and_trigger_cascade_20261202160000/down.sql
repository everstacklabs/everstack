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
END
$do$;

ALTER TABLE agent_triggers
    ADD CONSTRAINT agent_triggers_workflow_id_fkey
    FOREIGN KEY (workflow_id) REFERENCES workflows(id) ON DELETE SET NULL;

DROP TABLE IF EXISTS workflow_state;
