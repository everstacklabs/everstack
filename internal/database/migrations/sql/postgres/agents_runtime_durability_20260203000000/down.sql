DROP INDEX IF EXISTS everstack.idx_agent_sessions_instance_heartbeat;

ALTER TABLE everstack.agent_sessions
  DROP COLUMN IF EXISTS heartbeat_at,
  DROP COLUMN IF EXISTS instance_id;
