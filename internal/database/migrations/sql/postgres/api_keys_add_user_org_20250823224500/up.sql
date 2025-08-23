ALTER TABLE everstack.api_keys ADD COLUMN IF NOT EXISTS user_id TEXT;
ALTER TABLE everstack.api_keys ADD COLUMN IF NOT EXISTS org_id TEXT;
