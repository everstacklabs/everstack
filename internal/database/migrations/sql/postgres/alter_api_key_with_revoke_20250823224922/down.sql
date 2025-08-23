-- write your DOWN migration SQL here
ALTER TABLE everstack.api_keys DROP COLUMN revoked;
ALTER TABLE everstack.api_keys DROP COLUMN revoked_at;