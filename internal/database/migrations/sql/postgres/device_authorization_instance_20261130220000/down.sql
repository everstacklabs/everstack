-- Removing the binding must not turn existing instance grants into org grants.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_attribute
        WHERE attrelid = to_regclass('device_authorization_sessions')
          AND attname = 'instance_id' AND NOT attisdropped
    ) THEN
        DELETE FROM device_authorization_sessions WHERE instance_id IS NOT NULL;
    END IF;
END $$;
ALTER TABLE device_authorization_sessions DROP COLUMN IF EXISTS instance_id;
