-- User-built metrics dashboards (docs/design/observability-metrics-engine.md 4).
-- widgets is the console's widget spec list, validated against the metric
-- catalog on write. A dashboard is private to created_by unless shared is set.
CREATE TABLE IF NOT EXISTS custom_dashboards (
    id VARCHAR(255) PRIMARY KEY,
    tenant_id VARCHAR(255) NOT NULL,
    name VARCHAR(255) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    widgets JSONB NOT NULL DEFAULT '[]',
    layout_version INTEGER NOT NULL DEFAULT 1,
    shared BOOLEAN NOT NULL DEFAULT FALSE,
    created_by VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Lists read a tenant's own dashboards plus its shared ones, newest first.
CREATE INDEX IF NOT EXISTS idx_custom_dashboards_tenant_owner
    ON custom_dashboards(tenant_id, created_by);
CREATE INDEX IF NOT EXISTS idx_custom_dashboards_tenant_shared
    ON custom_dashboards(tenant_id, updated_at DESC) WHERE shared;

-- Tenant isolation policy, installed dormant to match
-- rls_tenant_isolation_20260507141542 (see channel_messages_20260807223643).
DO $do$
BEGIN
    IF to_regclass('custom_dashboards') IS NULL THEN
        RETURN;
    END IF;
    IF to_regclass('everstack.tenant_matches') IS NULL
       AND NOT EXISTS (
           SELECT 1 FROM pg_proc p
           JOIN pg_namespace n ON n.oid = p.pronamespace
           WHERE n.nspname = 'everstack' AND p.proname = 'tenant_matches'
       ) THEN
        RETURN;
    END IF;
    EXECUTE 'DROP POLICY IF EXISTS tenant_isolation ON custom_dashboards';
    EXECUTE 'CREATE POLICY tenant_isolation ON custom_dashboards FOR ALL '
         || 'USING (everstack.tenant_matches(tenant_id::text)) '
         || 'WITH CHECK (everstack.tenant_matches(tenant_id::text))';
END
$do$;
