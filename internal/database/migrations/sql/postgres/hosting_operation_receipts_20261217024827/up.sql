SET LOCAL lock_timeout = '5s';

-- A receipt must outlive deletion of the resources it identifies. These
-- are snapshots of the original request scope, never foreign keys or grants.
CREATE TABLE hosting_operation_receipts (
    tenant_id       text NOT NULL CHECK (octet_length(tenant_id) BETWEEN 1 AND 255),
    request_id      uuid NOT NULL CHECK (request_id <> '00000000-0000-0000-0000-000000000000'),
    actor_id        text NOT NULL CHECK (octet_length(actor_id) BETWEEN 1 AND 255),
    membership_id   text NOT NULL CHECK (octet_length(membership_id) BETWEEN 1 AND 255),
    operation       text NOT NULL CHECK (octet_length(operation) <= 64 AND operation ~ '^[a-z][a-z0-9_]*([.][a-z][a-z0-9_]*)+$'),
    project_id      text CHECK (octet_length(project_id) BETWEEN 1 AND 255),
    environment_id  text CHECK (octet_length(environment_id) BETWEEN 1 AND 255 AND project_id IS NOT NULL),
    component_id    text CHECK (octet_length(component_id) BETWEEN 1 AND 255 AND environment_id IS NOT NULL),
    mac_version     smallint NOT NULL CHECK (mac_version > 0),
    sealed_mac_key  text NOT NULL CHECK (sealed_mac_key LIKE 'evscred:%' AND octet_length(sealed_mac_key) <= 2048),
    input_mac       bytea NOT NULL CHECK (octet_length(input_mac) = 32),
    result          jsonb NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at      timestamptz NOT NULL DEFAULT statement_timestamp() + interval '168 hours',
    PRIMARY KEY (tenant_id, request_id),
    CHECK (expires_at > created_at AND expires_at <= created_at + interval '720 hours'),
    CHECK (jsonb_typeof(result) = 'object' AND result <> '{}' AND octet_length(result::text) <= 4096
        AND NOT jsonb_path_exists(result, '$.keyvalue() ? (
            !(@.key like_regex "^(id|[a-z][a-z0-9_]{0,28}_id)$") ||
            @.value.type() != "string" || !(@.value like_regex "^[A-Za-z0-9][A-Za-z0-9_-]{0,254}$")
        )'))
);

CREATE INDEX hosting_operation_receipts_expiry ON hosting_operation_receipts (expires_at, tenant_id, request_id);

-- The consent composer reads NULL as v1. Existing writers need no changes.
ALTER TABLE hosting_push_rules
    ADD COLUMN settings_digest_version smallint,
    ADD CONSTRAINT hosting_push_rules_digest_version_check
        CHECK (settings_digest_version IS NULL OR settings_digest_version BETWEEN 1 AND 3) NOT VALID;
