-- Tenant-scope runtime_config so customers in a hosted multi-tenant
-- gateway can edit their own settings without overwriting each other.
--
-- Before: UNIQUE(section) → one global row per section, last writer wins
-- across tenants.
-- After:  tenant_id TEXT + UNIQUE(tenant_id, section) → per-tenant rows.
--
-- Self-hosted users have a single tenant (often empty string from
-- ExtractTenantID); behaviour is unchanged for them. Hosted users get
-- their tenant_id from the auth context per request.
--
-- Existing rows: drop them. Defaults live in
-- internal/domain/runtime_config/models.go:GetDefaultConfig and are
-- materialised on first read for each tenant. The DB seed was a
-- convenience that no longer fits the per-tenant model.

ALTER TABLE runtime_config
    ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT '';

ALTER TABLE runtime_config
    DROP CONSTRAINT IF EXISTS runtime_config_section_key;

DROP INDEX IF EXISTS idx_runtime_config_section;

ALTER TABLE runtime_config
    ADD CONSTRAINT runtime_config_tenant_section_key
    UNIQUE (tenant_id, section);

CREATE INDEX IF NOT EXISTS idx_runtime_config_tenant_section
    ON runtime_config (tenant_id, section);

COMMENT ON COLUMN runtime_config.tenant_id IS 'Tenant scope. Empty string for self-hosted single-tenant deployments.';
