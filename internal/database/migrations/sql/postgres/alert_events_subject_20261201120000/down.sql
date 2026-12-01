DROP INDEX IF EXISTS uq_alert_events_keyed_subject;
DROP INDEX IF EXISTS uq_alert_events_active_subject;
ALTER TABLE alert_events DROP COLUMN IF EXISTS subject;
