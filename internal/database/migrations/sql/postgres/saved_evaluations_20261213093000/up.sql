-- A stored schedule already contains a complete run definition. Manual
-- definitions have an empty cron, no next occurrence and a disabled timer.
ALTER TABLE eval_schedules
    ADD COLUMN IF NOT EXISTS revision INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS pass_gates JSONB NOT NULL DEFAULT '[]',
    ADD COLUMN IF NOT EXISTS schedule_error TEXT NOT NULL DEFAULT '';

-- Preserve the submitted definition even when it is edited or removed.
ALTER TABLE eval_runs
    ADD COLUMN IF NOT EXISTS evaluation_revision INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS run_trigger TEXT NOT NULL DEFAULT 'manual',
    ADD COLUMN IF NOT EXISTS pass_gates JSONB NOT NULL DEFAULT '[]',
    ADD COLUMN IF NOT EXISTS scorer_snapshot JSONB,
    ADD COLUMN IF NOT EXISTS processing_failures INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS failure_reason TEXT NOT NULL DEFAULT '';
UPDATE eval_runs SET run_trigger = 'schedule'
    WHERE schedule_id IS NOT NULL AND evaluation_revision = 0 AND run_trigger = 'manual';

-- Metadata and reference answers must be as stable as the input hashes.
ALTER TABLE eval_run_items ADD COLUMN IF NOT EXISTS sample JSONB,
    ADD COLUMN IF NOT EXISTS correlation_id TEXT NOT NULL DEFAULT '';

ALTER TABLE score_configs DROP CONSTRAINT IF EXISTS score_configs_data_type_check;
ALTER TABLE score_configs ADD CONSTRAINT score_configs_data_type_check CHECK (
    data_type IN ('NUMERIC', 'CATEGORICAL', 'BOOLEAN', 'LLM_JUDGE', 'CODE_SCORER')
    OR data_type ~ '^BUILTIN_[A-Z0-9_]+$'
);
