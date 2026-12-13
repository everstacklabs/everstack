-- A run owns its results. A source item ID is a lineage identifier and may
-- come from a frozen version whose original row has since been removed.
-- Keep the FK to eval_runs and its retention/deletion behavior intact.
ALTER TABLE eval_run_items DROP CONSTRAINT IF EXISTS eval_run_items_dataset_item_id_fkey;
CREATE INDEX IF NOT EXISTS idx_eval_legacy_sample
    ON eval_run_items (tenant_id, dataset_item_id) WHERE sample IS NULL;
