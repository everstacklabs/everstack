-- Older gateways scan every column of alert_notification_targets.
CREATE UNIQUE INDEX IF NOT EXISTS alert_targets_id_tenant_key ON alert_notification_targets(id, tenant_id);
CREATE TABLE IF NOT EXISTS alert_destination_credentials (
    target_id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    ciphertext TEXT NOT NULL,
    FOREIGN KEY (target_id, tenant_id) REFERENCES alert_notification_targets(id, tenant_id) ON DELETE CASCADE
);

-- Older gateways map unknown destination types to "channel" when saving an edit.
CREATE OR REPLACE FUNCTION preserve_native_alert_destination_type() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'A native alert destination cannot change type' USING ERRCODE = '23514';
END $$;

DROP TRIGGER IF EXISTS preserve_destination_type ON alert_notification_targets;
CREATE TRIGGER preserve_destination_type BEFORE UPDATE OF target_type ON alert_notification_targets
    FOR EACH ROW WHEN (OLD.target_type IS DISTINCT FROM NEW.target_type AND
        OLD.target_type IN ('slack','discord','teams','pagerduty','google_chat'))
    EXECUTE FUNCTION preserve_native_alert_destination_type();

-- Record incident transitions in the same transaction as the alert change.
-- One row per event/destination lets a resolution supersede a pending acknowledgement.
CREATE TABLE IF NOT EXISTS alert_incident_transitions (
    event_id UUID NOT NULL REFERENCES alert_events(id) ON DELETE CASCADE,
    target_id UUID NOT NULL,
    tenant_id TEXT NOT NULL,
    action TEXT NOT NULL CHECK(action IN ('acknowledge', 'resolve')),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL DEFAULT now() + interval '24 hours',
    PRIMARY KEY(event_id, target_id),
    FOREIGN KEY(target_id, tenant_id) REFERENCES alert_notification_targets(id, tenant_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS alert_incident_transitions_due ON alert_incident_transitions(next_attempt_at);

DO $$
BEGIN
    IF to_regprocedure('everstack.tenant_matches(text)') IS NOT NULL THEN
        DROP POLICY IF EXISTS tenant_isolation ON alert_destination_credentials;
        CREATE POLICY tenant_isolation ON alert_destination_credentials
            USING (everstack.tenant_matches(tenant_id))
            WITH CHECK (everstack.tenant_matches(tenant_id));
        ALTER TABLE alert_destination_credentials ENABLE ROW LEVEL SECURITY;
        DROP POLICY IF EXISTS tenant_isolation ON alert_incident_transitions;
        CREATE POLICY tenant_isolation ON alert_incident_transitions
            USING (everstack.tenant_matches(tenant_id))
            WITH CHECK (everstack.tenant_matches(tenant_id));
        ALTER TABLE alert_incident_transitions ENABLE ROW LEVEL SECURITY;
    END IF;
END $$;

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

DROP TRIGGER IF EXISTS queue_incident_transition ON alert_events;
CREATE TRIGGER queue_incident_transition AFTER UPDATE OF status ON alert_events
    FOR EACH ROW WHEN (OLD.status IS DISTINCT FROM NEW.status AND NEW.status IN ('acknowledged','resolved'))
    EXECUTE FUNCTION queue_alert_incident_transition();

CREATE TABLE IF NOT EXISTS alert_slack_authorizations (
    state_hash BYTEA PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    user_id TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL DEFAULT now() + interval '10 minutes'
);
CREATE INDEX IF NOT EXISTS alert_slack_authorizations_expiry ON alert_slack_authorizations(expires_at);
DO $$
BEGIN
    IF to_regprocedure('everstack.tenant_matches(text)') IS NOT NULL THEN
        DROP POLICY IF EXISTS tenant_isolation ON alert_slack_authorizations;
        CREATE POLICY tenant_isolation ON alert_slack_authorizations
            USING (everstack.tenant_matches(tenant_id)) WITH CHECK (everstack.tenant_matches(tenant_id));
        ALTER TABLE alert_slack_authorizations ENABLE ROW LEVEL SECURITY;
    END IF;
END $$;
