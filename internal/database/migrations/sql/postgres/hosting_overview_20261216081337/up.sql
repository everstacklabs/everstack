SET LOCAL lock_timeout = '5s';

-- Replacing a placement starts a new observation interval even if the
-- component and the machine have both kept their IDs.
ALTER TABLE hosting_placements
    ADD COLUMN placement_id uuid NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN placed_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    ADD UNIQUE (tenant_id, placement_id);

-- Each gateway writes one bounded histogram per placement and minute.
-- No request bodies, URLs, headers or client identifiers.
CREATE TABLE hosting_request_minutes (
    tenant_id       text NOT NULL,
    placement_id    uuid NOT NULL,
    minute          timestamptz NOT NULL,
    replica_id      uuid NOT NULL,
    requests        bigint NOT NULL CHECK (requests >= 0),
    failed_requests bigint NOT NULL CHECK (failed_requests BETWEEN 0 AND requests),
    histogram       jsonb NOT NULL CHECK (jsonb_typeof(histogram) = 'object'),
    partial         boolean NOT NULL DEFAULT false,
    PRIMARY KEY (tenant_id, placement_id, minute, replica_id),
    FOREIGN KEY (tenant_id, placement_id)
        REFERENCES hosting_placements (tenant_id, placement_id) ON DELETE CASCADE
);
CREATE INDEX hosting_request_expiry ON hosting_request_minutes (minute);

CREATE TABLE hosting_issue_occurrences (
    tenant_id    text NOT NULL,
    placement_id uuid NOT NULL,
    signature    text NOT NULL,
    last_seen    timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, placement_id, signature),
    FOREIGN KEY (tenant_id, placement_id)
        REFERENCES hosting_placements (tenant_id, placement_id) ON DELETE CASCADE
);

-- Activity survives removal from an environment. Its navigation targets
-- are resolved against the original placement at read time.
CREATE TABLE hosting_activity (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id      text NOT NULL,
    project_id     text NOT NULL,
    environment_id text NOT NULL,
    placement_id   uuid NOT NULL,
    occurred_at    timestamptz NOT NULL DEFAULT statement_timestamp(),
    actor_id       text NOT NULL,
    action         text NOT NULL CHECK (action IN ('resource_added','resource_removed',
                       'release_served','variable_changed','database_linked','database_unlinked')),
    component_id   text NOT NULL,
    component_name text NOT NULL,
    resource_kind  text NOT NULL,
    sandbox_id     text,
    incarnation    text,
    service_id     text,
    release_id     text,
    variable_name  text,
    FOREIGN KEY (tenant_id, project_id, environment_id)
        REFERENCES hosting_environments (tenant_id, project_id, id) ON DELETE CASCADE
);
-- The retention floor is per project, even across environments.
CREATE INDEX hosting_recent_activity ON hosting_activity (tenant_id, project_id, occurred_at DESC, id DESC);
