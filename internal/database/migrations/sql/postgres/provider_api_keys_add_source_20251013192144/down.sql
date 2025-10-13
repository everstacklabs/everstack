DROP INDEX IF EXISTS everstack.idx_provider_api_keys_source;
ALTER TABLE everstack.provider_api_keys DROP CONSTRAINT IF EXISTS provider_api_keys_source_check;
ALTER TABLE everstack.provider_api_keys DROP COLUMN IF EXISTS source;

