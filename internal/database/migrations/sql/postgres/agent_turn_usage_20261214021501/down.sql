-- The corrected counters continue to describe the canonical turns.
ALTER TABLE agent_session_turns DROP COLUMN IF EXISTS model_calls;
