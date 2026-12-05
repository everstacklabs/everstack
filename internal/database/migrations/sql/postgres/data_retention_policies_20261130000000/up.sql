-- Policy is platform metadata shared by organization instances and replicas.
CREATE SCHEMA IF NOT EXISTS everstack;
CREATE TABLE IF NOT EXISTS everstack.data_retention_policies (
    organization_id TEXT NOT NULL,
    instance_id TEXT NOT NULL DEFAULT '', -- empty means organization-wide
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
    updated_by TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (organization_id, instance_id)
);
CREATE INDEX IF NOT EXISTS data_retention_enabled ON everstack.data_retention_policies (organization_id) WHERE enabled;
CREATE TABLE IF NOT EXISTS everstack.data_retention_audit (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    organization_id TEXT NOT NULL,
    instance_id TEXT NOT NULL,
    enabled BOOLEAN NOT NULL,
    version BIGINT NOT NULL,
    actor_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS data_retention_audit_scope ON everstack.data_retention_audit (organization_id, instance_id, created_at);
