DROP INDEX IF EXISTS eval_run_number_by_definition;
ALTER TABLE eval_runs DROP COLUMN IF EXISTS run_number;
ALTER TABLE eval_schedules DROP COLUMN IF EXISTS last_run_number;
