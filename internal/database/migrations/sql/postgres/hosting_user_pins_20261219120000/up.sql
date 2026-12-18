SET LOCAL lock_timeout = '5s';

-- Pinned and Recent in the Deployments sidebar, one list each per person per
-- instance. The person is the verified platform user id from the session,
-- never a value from a request. Only references are kept: names are read
-- again, with the reader's own access, every time the lists are served.
CREATE TABLE hosting_user_pins (
    tenant_id        text NOT NULL,
    platform_user_id text NOT NULL,
    ref_kind         text NOT NULL CHECK (ref_kind IN ('project','app','worker','sandbox','postgres','redis','function','site','bucket')),
    ref_id           text NOT NULL,
    position         int NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, platform_user_id, ref_kind, ref_id)
);

CREATE TABLE hosting_user_recents (
    tenant_id        text NOT NULL,
    platform_user_id text NOT NULL,
    ref_kind         text NOT NULL,
    ref_id           text NOT NULL,
    opened_at        timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, platform_user_id, ref_kind, ref_id)
);
