ALTER TABLE everstack.mcp_oauth_states
ADD COLUMN IF NOT EXISTS client_secret TEXT NOT NULL DEFAULT '';
