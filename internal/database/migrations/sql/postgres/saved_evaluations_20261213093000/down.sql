-- Never dispatch built-in parameters as judge prompts on an older binary.
-- Rollback requires explicit operator handling of incompatible definitions.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM score_configs WHERE data_type ~ '^BUILTIN_') THEN
        RAISE EXCEPTION 'Cannot downgrade while built-in score configs exist';
    END IF;
END $$;
ALTER TABLE score_configs DROP CONSTRAINT IF EXISTS score_configs_data_type_check;
ALTER TABLE score_configs ADD CONSTRAINT score_configs_data_type_check
    CHECK (data_type IN ('NUMERIC', 'CATEGORICAL', 'BOOLEAN', 'LLM_JUDGE', 'CODE_SCORER'));
ALTER TABLE eval_run_items DROP COLUMN IF EXISTS sample, DROP COLUMN IF EXISTS correlation_id;
ALTER TABLE eval_runs
    DROP COLUMN IF EXISTS evaluation_revision,
    DROP COLUMN IF EXISTS run_trigger,
    DROP COLUMN IF EXISTS pass_gates,
    DROP COLUMN IF EXISTS scorer_snapshot,
    DROP COLUMN IF EXISTS processing_failures,
    DROP COLUMN IF EXISTS failure_reason;
ALTER TABLE eval_schedules
    DROP COLUMN IF EXISTS revision,
    DROP COLUMN IF EXISTS pass_gates,
    DROP COLUMN IF EXISTS schedule_error;
