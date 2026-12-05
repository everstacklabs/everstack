ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS policy_updated_at TIMESTAMPTZ NOT NULL DEFAULT '-infinity';
-- Authoritative policy survives projection replay/rebuild. Back up alongside
-- api_key_hash_upgrades; no cascading foreign key to the projected key row.
CREATE TABLE IF NOT EXISTS api_key_policy_updates (
 key_id UUID PRIMARY KEY,
 org_id TEXT NOT NULL,
 name TEXT NOT NULL,
 surfaces TEXT[] NULL,
 updated_at TIMESTAMPTZ NOT NULL
);
