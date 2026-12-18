DROP TRIGGER IF EXISTS preserve_destination_type ON alert_notification_targets;
DROP FUNCTION IF EXISTS preserve_native_alert_destination_type();
DROP TRIGGER IF EXISTS queue_incident_transition ON alert_events;
DROP FUNCTION IF EXISTS queue_alert_incident_transition();
DROP TABLE IF EXISTS alert_incident_transitions;
-- These kinds require the credentials being removed by this downgrade.
DELETE FROM alert_notification_targets WHERE target_type IN ('slack','discord','teams','pagerduty','google_chat');
DROP TABLE IF EXISTS alert_destination_credentials;
DROP INDEX IF EXISTS alert_targets_id_tenant_key;
DROP TABLE IF EXISTS alert_slack_authorizations;
