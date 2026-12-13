CREATE INDEX IF NOT EXISTS review_run_links ON annotation_queue_items (tenant_id,eval_run_id)
    WHERE eval_run_id<>'';
CREATE INDEX IF NOT EXISTS review_trace_links ON annotation_queue_items (tenant_id,queue_id,trace_id,observation_id);
