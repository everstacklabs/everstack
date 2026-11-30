-- Removing the binding must not turn existing instance grants into org grants.
DELETE FROM device_authorization_sessions WHERE instance_id IS NOT NULL;
ALTER TABLE device_authorization_sessions DROP COLUMN IF EXISTS instance_id;
