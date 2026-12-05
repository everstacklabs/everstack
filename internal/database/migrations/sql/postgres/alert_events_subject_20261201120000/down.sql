DROP INDEX IF EXISTS idx_alert_events_issue_pending;
ALTER TABLE alert_events DROP COLUMN IF EXISTS issue_payload;
DROP INDEX IF EXISTS idx_alert_events_keyed_fired;
DROP INDEX IF EXISTS uq_alert_events_keyed_subject;
DROP INDEX IF EXISTS uq_alert_events_active_subject;
ALTER TABLE alert_events DROP COLUMN IF EXISTS delivery_attempts;
ALTER TABLE alert_events DROP COLUMN IF EXISTS subject;
