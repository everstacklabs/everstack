-- Preserve results for deleted sources during rollback. New writes follow
-- the old constraint. Only validate old rows if every source still exists.
DROP INDEX IF EXISTS idx_eval_legacy_sample;
ALTER TABLE eval_run_items ADD CONSTRAINT eval_run_items_dataset_item_id_fkey
    FOREIGN KEY (dataset_item_id) REFERENCES dataset_items(id) ON DELETE CASCADE NOT VALID;
DO $$ BEGIN
    IF NOT EXISTS (
        SELECT FROM eval_run_items i LEFT JOIN dataset_items d ON d.id = i.dataset_item_id
        WHERE d.id IS NULL
    ) THEN
        ALTER TABLE eval_run_items VALIDATE CONSTRAINT eval_run_items_dataset_item_id_fkey;
    END IF;
END $$;
