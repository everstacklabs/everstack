-- Remove channels with no agent before restoring NOT NULL
DELETE FROM everstack.channel_configs WHERE agent_id IS NULL;

ALTER TABLE everstack.channel_configs ALTER COLUMN agent_id SET NOT NULL;
