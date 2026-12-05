-- Nullable for existing standalone and direct cloud grants. Managed cloud
-- grants persist their server-resolved instance before the user approves them.
ALTER TABLE device_authorization_sessions
    ADD COLUMN IF NOT EXISTS instance_id UUID;
