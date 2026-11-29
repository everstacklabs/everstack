ALTER TABLE api_keys ADD COLUMN hash_version bigint NOT NULL DEFAULT 0 CHECK (hash_version >= 0);
ALTER TABLE agent_deployment_keys ADD COLUMN hash_version bigint NOT NULL DEFAULT 0 CHECK (hash_version >= 0);

-- Authentication upgrades are authoritative state, not a disposable projection.
-- Keep this table when replaying/rebuilding api_keys, and include it in backups.
-- There is deliberately no cascading foreign key to the projected key row.
CREATE TABLE api_key_hash_upgrades (
    key_id uuid PRIMARY KEY,
    hash text NOT NULL,
    hash_version bigint NOT NULL CHECK (hash_version > 0),
    upgraded_at timestamptz NOT NULL DEFAULT now()
);
