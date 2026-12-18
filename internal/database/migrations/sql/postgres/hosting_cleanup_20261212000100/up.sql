ALTER TABLE site_versions ADD COLUMN IF NOT EXISTS cleanup_attempted_at TIMESTAMPTZ;
