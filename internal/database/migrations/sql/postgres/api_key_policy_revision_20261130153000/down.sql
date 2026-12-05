-- Keep authoritative policies on rollback so a later upgrade can restore them.
-- Older gateways reject scoped hashes; never convert them to unrestricted keys.
ALTER TABLE api_keys DROP COLUMN IF EXISTS policy_updated_at;
