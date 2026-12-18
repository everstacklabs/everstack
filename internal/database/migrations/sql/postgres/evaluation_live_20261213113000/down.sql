DROP INDEX IF EXISTS eval_runs_scorers;
DROP INDEX IF EXISTS sampling_eval_owner;
ALTER TABLE sampling_eval_rules
    DROP COLUMN IF EXISTS claim_token,
    DROP COLUMN IF EXISTS claim_until,
    DROP COLUMN IF EXISTS last_processed_trace_id,
    DROP COLUMN IF EXISTS last_run_matched,
    DROP COLUMN IF EXISTS last_run_scores,
    DROP COLUMN IF EXISTS revision,
    DROP COLUMN IF EXISTS evaluation_id;
