SET LOCAL lock_timeout = '5s';

-- One row per person per instance: when they last opened Deployments, and
-- the visit before that, which "Changed since your last visit" reads. The
-- person is the verified platform user id from the session, never a value
-- from a request body.
CREATE TABLE hosting_user_visits (
    tenant_id        text NOT NULL,
    platform_user_id text NOT NULL,
    seen_at          timestamptz NOT NULL,
    previous_seen_at timestamptz,
    PRIMARY KEY (tenant_id, platform_user_id)
);
