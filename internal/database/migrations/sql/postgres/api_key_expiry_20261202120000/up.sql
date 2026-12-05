-- Optional expiry, fixed when the key is created. NULL never expires.
-- Every key lookup refuses a key whose expires_at has passed.
ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ NULL;
