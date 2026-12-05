ALTER TABLE sandbox_instances
    ADD COLUMN create_runner text NOT NULL DEFAULT '',
    ADD COLUMN create_fingerprint text NOT NULL DEFAULT '';

-- Keep probe traffic off sandbox_instances and its lifecycle notification triggers.
CREATE TABLE sandbox_health_observations (
    sandbox_id varchar(255) PRIMARY KEY REFERENCES sandbox_instances(id) ON DELETE CASCADE,
    run_id text NOT NULL,
    checked_at timestamptz NOT NULL,
    missing_since timestamptz
);
