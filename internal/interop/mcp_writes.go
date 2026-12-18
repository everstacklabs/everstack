package interop

import "context"

const SettingMCPWriteTools = "mcp_write_tools_enabled"

// The dashboard must be able to display the same default as the MCP server
// without persisting a decision on a read-only settings request.
const mcpWriteDefault = `NOT (
 EXISTS (SELECT 1 FROM api_keys WHERE COALESCE(NULLIF(instance_id,''), org_id)=$1
 AND created_at < (SELECT deployed_at FROM mcp_write_tools_rollout WHERE singleton))
 OR EXISTS (SELECT 1 FROM agent_definitions WHERE tenant_id::text=$1
 AND created_at < (SELECT deployed_at FROM mcp_write_tools_rollout WHERE singleton))
 OR EXISTS (SELECT 1 FROM sandbox_instances WHERE tenant_id=$1
 AND created_at < (SELECT deployed_at FROM mcp_write_tools_rollout WHERE singleton))
 OR EXISTS (SELECT 1 FROM onboarding_milestones WHERE tenant_id=$1 AND milestone='agent_connected' AND detail->>'backfilled'='true')
 OR EXISTS (SELECT 1 FROM api_key_activity_daily WHERE tenant_id=$1 AND surface='mcp'
 AND day < (SELECT (deployed_at AT TIME ZONE 'UTC')::date FROM mcp_write_tools_rollout WHERE singleton))
 ) FROM mcp_write_tools_rollout WHERE singleton`

func (s *Store) readWriteToolsEnabled(ctx context.Context, tenant string, settings map[string]bool) (bool, error) {
	if tenant == "" {
		return false, ErrNoTenant
	}
	if enabled, ok := settings[SettingMCPWriteTools]; ok {
		return enabled, nil
	}
	var enabled bool
	err := s.db.GetContext(ctx, &enabled, "SELECT "+mcpWriteDefault, tenant)
	return enabled, err
}

// MCPWriteToolsEnabled persists the initial default once. A backfilled MCP
// connection, or an API key, agent, sandbox or MCP activity predating deployment
// means an existing tenant, default OFF.
// The migration snapshots same-day history since activity rows have day precision.
// This uses the existing tool settings store so the existing settings endpoint
// can explicitly opt a tenant in or out. Lookup failures must fail closed.
func (s *Store) MCPWriteToolsEnabled(ctx context.Context, tenant string) (bool, error) {
	if tenant == "" {
		return false, ErrNoTenant
	}
	var enabled bool
	err := s.db.GetContext(ctx, &enabled, `INSERT INTO mcp_tool_settings (tenant_id, tool_name, enabled)
 SELECT $1, 'mcp_write_tools_enabled', `+mcpWriteDefault+`
 ON CONFLICT (tenant_id, tool_name) DO UPDATE SET enabled=mcp_tool_settings.enabled
 RETURNING enabled`, tenant)
	if err != nil {
		return false, err
	}
	return enabled, nil
}
