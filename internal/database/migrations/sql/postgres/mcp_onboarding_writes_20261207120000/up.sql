-- A durable deploy boundary, not process start time (replicas and restarts agree).
CREATE TABLE IF NOT EXISTS mcp_write_tools_rollout (
 singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
 deployed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
INSERT INTO mcp_write_tools_rollout (singleton) VALUES (TRUE) ON CONFLICT DO NOTHING;
-- Snapshot all tenants with API keys (including revoked keys), agents, sandboxes
-- and prior MCP history.
INSERT INTO mcp_tool_settings (tenant_id, tool_name, enabled)
 SELECT tenant_id, 'mcp_write_tools_enabled', FALSE FROM (
 SELECT DISTINCT COALESCE(NULLIF(instance_id,''), org_id) AS tenant_id FROM api_keys
 WHERE COALESCE(NULLIF(instance_id,''), org_id) IS NOT NULL
 AND COALESCE(NULLIF(instance_id,''), org_id) <> ''
 UNION SELECT DISTINCT tenant_id::text FROM agent_definitions
 UNION SELECT DISTINCT tenant_id FROM sandbox_instances WHERE tenant_id <> ''
 UNION SELECT DISTINCT tenant_id FROM api_key_activity_daily WHERE surface = 'mcp'
 UNION SELECT tenant_id FROM onboarding_milestones
 WHERE milestone = 'agent_connected' AND detail->>'backfilled' = 'true'
 ) AS existing ON CONFLICT DO NOTHING;
