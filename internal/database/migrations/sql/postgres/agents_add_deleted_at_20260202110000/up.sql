ALTER TABLE everstack.agent_definitions ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;
