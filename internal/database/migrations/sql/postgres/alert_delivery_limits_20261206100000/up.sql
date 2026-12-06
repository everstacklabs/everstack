CREATE TABLE IF NOT EXISTS alert_email_daily_quota (
    tenant_id TEXT NOT NULL,
    day DATE NOT NULL,
    recipients INTEGER NOT NULL CHECK (recipients > 0),
    PRIMARY KEY (tenant_id, day)
);

CREATE TABLE IF NOT EXISTS alert_email_test_quota (
    tenant_id TEXT PRIMARY KEY,
    recent_sends TIMESTAMPTZ[] NOT NULL
);

DO $$
BEGIN
    IF to_regprocedure('everstack.tenant_matches(text)') IS NOT NULL THEN
        DROP POLICY IF EXISTS tenant_isolation ON alert_email_daily_quota;
        CREATE POLICY tenant_isolation ON alert_email_daily_quota
            USING (everstack.tenant_matches(tenant_id))
            WITH CHECK (everstack.tenant_matches(tenant_id));
        ALTER TABLE alert_email_daily_quota ENABLE ROW LEVEL SECURITY;

        DROP POLICY IF EXISTS tenant_isolation ON alert_email_test_quota;
        CREATE POLICY tenant_isolation ON alert_email_test_quota
            USING (everstack.tenant_matches(tenant_id))
            WITH CHECK (everstack.tenant_matches(tenant_id));
        ALTER TABLE alert_email_test_quota ENABLE ROW LEVEL SECURITY;
    END IF;
END $$;

ALTER TABLE alert_events
    ADD COLUMN IF NOT EXISTS email_quota_denied_targets UUID[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS pagerduty_triggered_targets UUID[];

CREATE OR REPLACE FUNCTION queue_alert_incident_transition() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO alert_incident_transitions(event_id, target_id, tenant_id, action)
    SELECT NEW.id, t.id, t.tenant_id, CASE NEW.status WHEN 'acknowledged' THEN 'acknowledge' ELSE 'resolve' END
      FROM alert_rule_targets rt JOIN alert_notification_targets t ON rt.target_id = t.id
      JOIN alert_rules r ON r.id = rt.alert_rule_id AND r.tenant_id = t.tenant_id
     WHERE rt.alert_rule_id = NEW.alert_rule_id AND t.tenant_id = NEW.tenant_id
       AND t.target_type = 'pagerduty' AND
       array_position(ARRAY['info','warning','critical'],r.severity) >= array_position(ARRAY['info','warning','critical'],t.min_severity)
       -- Older events lack per-target receipts. Attempt cleanup for their
       -- matching destinations using the same incident key as the trigger.
       AND (NEW.pagerduty_triggered_targets IS NULL OR t.id = ANY(NEW.pagerduty_triggered_targets))
    ON CONFLICT (event_id, target_id) DO UPDATE
      SET action = EXCLUDED.action, next_attempt_at = now(), expires_at = EXCLUDED.expires_at;
    RETURN NEW;
END $$;
