DROP INDEX IF EXISTS eval_draft_source;
ALTER TABLE annotation_queue_items DROP COLUMN IF EXISTS live_evidence;
