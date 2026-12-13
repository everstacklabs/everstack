-- Keep lineage separate from observability. Reading model input and output
-- still goes through the evaluation service and its normal permissions.
ALTER TABLE annotation_queue_items
  ADD COLUMN IF NOT EXISTS eval_run_id VARCHAR(255) NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS eval_run_item_id VARCHAR(255) NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS review_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE annotation_item_scores
  ADD COLUMN IF NOT EXISTS value JSONB,
  ADD COLUMN IF NOT EXISTS reason TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS scorer_name TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS output_type TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS annotation_review_pending
  ON annotation_queue_items (tenant_id, queue_id, status, priority DESC, created_at, id);
CREATE INDEX IF NOT EXISTS annotation_review_grades
  ON annotation_item_scores (tenant_id, score_config_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS annotation_review_example
  ON annotation_queue_items (tenant_id, queue_id, eval_run_item_id)
  WHERE eval_run_item_id <> '';
