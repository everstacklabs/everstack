-- A live rule can be managed from a saved evaluation. Preserve standalone
-- rules and prevent silent orphaning of a paid trigger when deleting an eval.
ALTER TABLE sampling_eval_rules
    ADD COLUMN IF NOT EXISTS evaluation_id TEXT REFERENCES eval_schedules(id) ON DELETE RESTRICT,
    ADD COLUMN IF NOT EXISTS revision INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS last_run_matched INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_run_scores INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_processed_trace_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS claim_token TEXT,
    ADD COLUMN IF NOT EXISTS claim_until TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS sampling_eval_owner ON sampling_eval_rules (tenant_id, evaluation_id);
CREATE INDEX IF NOT EXISTS eval_runs_scorers ON eval_runs USING gin (scorer_config_ids);
