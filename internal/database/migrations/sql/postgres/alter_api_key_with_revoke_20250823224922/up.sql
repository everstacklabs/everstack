-- write your UP migration SQL here
ALTER TABLE everstack.api_keys ADD COLUMN revoked BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE everstack.api_keys ADD COLUMN revoked_at TIMESTAMP WITH TIME ZONE;