ALTER TABLE agent_triggers DROP CONSTRAINT IF EXISTS agent_triggers_workflow_id_fkey;
ALTER TABLE agent_triggers
    ADD CONSTRAINT agent_triggers_workflow_id_fkey
    FOREIGN KEY (workflow_id) REFERENCES workflows(id) ON DELETE SET NULL;

DROP TABLE IF EXISTS workflow_state;
