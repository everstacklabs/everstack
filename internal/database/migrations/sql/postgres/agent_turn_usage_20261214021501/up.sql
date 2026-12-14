-- NULL on legacy rows means there is no immutable, per-dispatch evidence.
-- Do not infer past prices from today's agent definitions or rate card.
ALTER TABLE agent_session_turns ADD COLUMN IF NOT EXISTS model_calls JSONB;

-- Repair counters only. This has no financial side effects. A real gap in
-- turn numbers must not create a fictitious turn or lose a later turn.
WITH actual AS (
    SELECT s.id, count(t.id) AS turns, COALESCE(sum(t.total_tokens), 0) AS tokens
    FROM agent_sessions s
    LEFT JOIN agent_session_turns t ON t.session_id = s.id
    GROUP BY s.id
)
UPDATE agent_sessions s SET turn_count = actual.turns, total_tokens = actual.tokens
FROM actual WHERE s.id = actual.id
    AND (s.turn_count, s.total_tokens) IS DISTINCT FROM (actual.turns, actual.tokens);
