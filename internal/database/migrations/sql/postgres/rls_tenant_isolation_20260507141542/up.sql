-- Tenant isolation via Row-Level Security — POLICY INSTALLATION ONLY.
--
-- This migration installs the helper function and CREATEs every
-- per-table policy, but does NOT call `ALTER TABLE … ENABLE ROW LEVEL
-- SECURITY`. Without that ALTER, the policies are dormant — Postgres
-- skips policy evaluation for tables where RLS is disabled. This is
-- intentional: enabling RLS today would break every existing handler
-- that calls `s.db.SelectContext(...)` without going through
-- internal/database.RunWithTenant, because the policies would
-- evaluate to NULL (no app.current_tenant set) and return zero rows.
--
-- The staged rollout is:
--   1. (this migration) — install function + policies dormant.
--   2. Add a connection-checkout hook that sets `app.current_tenant`
--      from request context, and convert every handler / projection
--      / worker to either set the GUC explicitly or use the
--      RunWithTenant / RunWithBypass helpers.
--   3. Per-table follow-up migrations issue `ALTER TABLE <t> ENABLE
--      ROW LEVEL SECURITY; ALTER TABLE <t> FORCE ROW LEVEL SECURITY`
--      once that table's call sites are confirmed.
--
-- Why install dormant: catching the bug-rot. If a future handler
-- forgets `WHERE tenant_id = $N`, RLS — once enabled per table —
-- automatically returns zero rows instead of leaking. The policies
-- being already in place removes the friction of writing them on
-- the same day as the activation migration.

-- ---------------------------------------------------------------------------
-- Helper function shared by every policy. Centralises the bypass check.
-- Predicate semantics:
--   * if app.bypass_rls = 'on' (system-internal callers) → match.
--   * else if app.current_tenant is NULL/'' → no match (fail closed).
--   * else require row.tenant_id::text = app.current_tenant.
-- ---------------------------------------------------------------------------

CREATE OR REPLACE FUNCTION everstack.tenant_matches(row_tenant_id text)
RETURNS boolean
LANGUAGE sql
STABLE
AS $$
    SELECT current_setting('app.bypass_rls', true) = 'on'
        OR (
            current_setting('app.current_tenant', true) IS NOT NULL
            AND current_setting('app.current_tenant', true) <> ''
            AND row_tenant_id = current_setting('app.current_tenant', true)
        );
$$;

COMMENT ON FUNCTION everstack.tenant_matches(text) IS
    'RLS policy helper. Returns true when the row''s tenant matches '
    'app.current_tenant, or when app.bypass_rls is on.';

-- ---------------------------------------------------------------------------
-- Policies. RLS is NOT enabled on these tables yet — these are
-- inert until a follow-up migration calls ALTER TABLE … ENABLE ROW
-- LEVEL SECURITY per-table.
-- ---------------------------------------------------------------------------

-- Agents
CREATE POLICY tenant_isolation ON agent_definitions      FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_sessions         FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_approval_reviews FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_branches         FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_digests          FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_messages         FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_triggers         FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_deployments      FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_jobs             FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON agent_memory           FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));

-- Workflows
CREATE POLICY tenant_isolation ON workflows              FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON workflow_executions    FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON workflow_versions      FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));

-- Functions
CREATE POLICY tenant_isolation ON functions              FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));

-- Channels
CREATE POLICY tenant_isolation ON channel_configs        FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));

-- MCP
CREATE POLICY tenant_isolation ON mcp_servers            FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON mcp_oauth_state        FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));

-- Alerts
CREATE POLICY tenant_isolation ON alert_rules                 FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON alert_notification_targets  FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON alert_events                FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));

-- Voice
CREATE POLICY tenant_isolation ON voice_clone_profiles   FOR ALL USING (everstack.tenant_matches(org_id::text)) WITH CHECK (everstack.tenant_matches(org_id::text));

-- Memory / Datasets / Evals / Object storage
CREATE POLICY tenant_isolation ON memory_stores          FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON memory_request_log     FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON datasets               FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON eval_runs              FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON object_storage_configs FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));

-- Sandbox
CREATE POLICY tenant_isolation ON sandbox_events         FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON sandbox_git_source     FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON sandbox_usage_records  FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
CREATE POLICY tenant_isolation ON billing_usage_records  FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));

-- SSH / user-scoped
CREATE POLICY tenant_isolation ON user_ssh_keys          FOR ALL USING (everstack.tenant_matches(tenant_id::text)) WITH CHECK (everstack.tenant_matches(tenant_id::text));
