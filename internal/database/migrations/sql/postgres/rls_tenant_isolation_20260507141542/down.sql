-- Drops every policy + the helper. Note: this migration only CREATEs
-- policies (RLS is not enabled by it), so the inverse is just DROP.
-- Per-table ENABLE ROW LEVEL SECURITY follows in separate migrations
-- and has its own down.sql.

DROP POLICY IF EXISTS tenant_isolation ON agent_definitions;
DROP POLICY IF EXISTS tenant_isolation ON agent_sessions;
DROP POLICY IF EXISTS tenant_isolation ON agent_approval_reviews;
DROP POLICY IF EXISTS tenant_isolation ON agent_branches;
DROP POLICY IF EXISTS tenant_isolation ON agent_digests;
DROP POLICY IF EXISTS tenant_isolation ON agent_messages;
DROP POLICY IF EXISTS tenant_isolation ON agent_triggers;
DROP POLICY IF EXISTS tenant_isolation ON agent_deployments;
DROP POLICY IF EXISTS tenant_isolation ON agent_jobs;
DROP POLICY IF EXISTS tenant_isolation ON agent_memory;

DROP POLICY IF EXISTS tenant_isolation ON workflows;
DROP POLICY IF EXISTS tenant_isolation ON workflow_executions;
DROP POLICY IF EXISTS tenant_isolation ON workflow_versions;

DROP POLICY IF EXISTS tenant_isolation ON functions;

DROP POLICY IF EXISTS tenant_isolation ON channel_configs;

DROP POLICY IF EXISTS tenant_isolation ON mcp_servers;
DROP POLICY IF EXISTS tenant_isolation ON mcp_oauth_state;

DROP POLICY IF EXISTS tenant_isolation ON alert_rules;
DROP POLICY IF EXISTS tenant_isolation ON alert_notification_targets;
DROP POLICY IF EXISTS tenant_isolation ON alert_events;

DROP POLICY IF EXISTS tenant_isolation ON voice_clone_profiles;

DROP POLICY IF EXISTS tenant_isolation ON memory_stores;
DROP POLICY IF EXISTS tenant_isolation ON memory_request_log;
DROP POLICY IF EXISTS tenant_isolation ON datasets;
DROP POLICY IF EXISTS tenant_isolation ON eval_runs;
DROP POLICY IF EXISTS tenant_isolation ON object_storage_configs;

DROP POLICY IF EXISTS tenant_isolation ON sandbox_events;
DROP POLICY IF EXISTS tenant_isolation ON sandbox_git_source;
DROP POLICY IF EXISTS tenant_isolation ON sandbox_usage_records;
DROP POLICY IF EXISTS tenant_isolation ON billing_usage_records;

DROP POLICY IF EXISTS tenant_isolation ON user_ssh_keys;

DROP FUNCTION IF EXISTS everstack.tenant_matches(text);
