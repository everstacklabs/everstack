CREATE OR REPLACE FUNCTION queue_alert_incident_transition() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO alert_incident_transitions(event_id, target_id, tenant_id, action)
    SELECT NEW.id, t.id, t.tenant_id, CASE NEW.status WHEN 'acknowledged' THEN 'acknowledge' ELSE 'resolve' END
      FROM alert_rule_targets rt JOIN alert_notification_targets t ON rt.target_id = t.id
      JOIN alert_rules r ON r.id = rt.alert_rule_id AND r.tenant_id = t.tenant_id
     WHERE rt.alert_rule_id = NEW.alert_rule_id AND t.tenant_id = NEW.tenant_id AND t.enabled
       AND t.target_type = 'pagerduty' AND
       array_position(ARRAY['info','warning','critical'],r.severity) >= array_position(ARRAY['info','warning','critical'],t.min_severity)
    ON CONFLICT (event_id, target_id) DO UPDATE
      SET action = EXCLUDED.action, next_attempt_at = now(), expires_at = EXCLUDED.expires_at;
    RETURN NEW;
END $$;

ALTER TABLE alert_events
    DROP COLUMN IF EXISTS pagerduty_triggered_targets,
    DROP COLUMN IF EXISTS email_quota_denied_targets;

DROP TABLE IF EXISTS alert_email_test_quota;
DROP TABLE IF EXISTS alert_email_daily_quota;
