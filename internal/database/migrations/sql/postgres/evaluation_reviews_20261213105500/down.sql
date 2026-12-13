DROP INDEX IF EXISTS annotation_review_example;
DROP INDEX IF EXISTS annotation_review_grades;
DROP INDEX IF EXISTS annotation_review_pending;
ALTER TABLE annotation_item_scores
  DROP COLUMN IF EXISTS output_type, DROP COLUMN IF EXISTS scorer_name,
  DROP COLUMN IF EXISTS reason, DROP COLUMN IF EXISTS value;
ALTER TABLE annotation_queue_items
  DROP COLUMN IF EXISTS review_revision,
  DROP COLUMN IF EXISTS eval_run_item_id, DROP COLUMN IF EXISTS eval_run_id;
