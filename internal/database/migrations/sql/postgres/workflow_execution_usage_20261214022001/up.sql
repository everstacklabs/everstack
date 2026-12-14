-- Old rows contain only the last response. Leave their per-call evidence
-- absent rather than reconstructing an estimate at today's prices.
ALTER TABLE workflow_executions ADD COLUMN IF NOT EXISTS model_calls JSONB;
