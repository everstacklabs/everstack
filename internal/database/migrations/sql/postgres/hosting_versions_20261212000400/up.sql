-- Intent survives a crash between replacing the public manifest and
-- committing the new database pointer. Only interrupted writes need repair.
ALTER TABLE sites ADD COLUMN manifest_repair_at timestamptz;
CREATE INDEX sites_manifest_repair_due ON sites(manifest_repair_at)
    WHERE manifest_repair_at IS NOT NULL;

-- Keep storage charged and keys reserved until cleanup succeeds.
ALTER TABLE site_versions ADD COLUMN retire_requested_at timestamptz;
CREATE INDEX site_versions_retiring ON site_versions(created_at)
    WHERE retire_requested_at IS NOT NULL AND status = 'finalized';
