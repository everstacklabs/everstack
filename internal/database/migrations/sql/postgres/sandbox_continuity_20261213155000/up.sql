-- Only a completed, verified object write can establish a durable save.
-- Leave old rows unclassified. A stop timestamp alone proves no upload.
ALTER TABLE sandbox_instances
    ADD COLUMN IF NOT EXISTS sleep_reason text,
    ADD COLUMN IF NOT EXISTS workspace_verified_at timestamptz;
