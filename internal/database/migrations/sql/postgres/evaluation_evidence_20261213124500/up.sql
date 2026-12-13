-- A flagged live answer has no eval_run_item. Remember the rule, scorer
-- and decision at enqueue time. Never copy the request or answer into
-- the queue. A later scorer edit must not change historical agreement.
ALTER TABLE annotation_queue_items ADD COLUMN IF NOT EXISTS live_evidence JSONB;

CREATE INDEX IF NOT EXISTS eval_draft_source
  ON eval_runs (tenant_id, (eval_config->'playground'->>'run_id'))
  WHERE run_trigger='playground';
