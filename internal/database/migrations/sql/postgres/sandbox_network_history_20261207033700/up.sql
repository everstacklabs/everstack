CREATE TABLE sandbox_network_samples (
    tenant_id text NOT NULL,
    sandbox_id text NOT NULL,
    collected_at timestamptz NOT NULL,
    run_start timestamptz NOT NULL,
    rx bigint NOT NULL,
    tx bigint NOT NULL,
    PRIMARY KEY (tenant_id, sandbox_id, collected_at)
);
CREATE INDEX sandbox_network_samples_expiry ON sandbox_network_samples (collected_at);

CREATE TABLE sandbox_network_activity (
    tenant_id text NOT NULL,
    sandbox_id text NOT NULL,
    minute timestamptz NOT NULL,
    direction text NOT NULL,
    target text NOT NULL,
    outcome text NOT NULL,
    source text NOT NULL,
    count bigint NOT NULL,
    first_seen timestamptz NOT NULL,
    last_seen timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, sandbox_id, minute, direction, target, outcome, source)
);
CREATE INDEX sandbox_network_activity_expiry ON sandbox_network_activity (minute);
