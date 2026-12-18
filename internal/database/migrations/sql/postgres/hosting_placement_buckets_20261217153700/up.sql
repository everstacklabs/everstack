SET LOCAL lock_timeout = '5s';

-- The legacy component kinds and machine/database FKs stay unchanged.
CREATE TABLE hosting_product_placements (
    tenant_id           text NOT NULL,
    project_id          text NOT NULL,
    environment_id      text NOT NULL,
    component_id        text NOT NULL,
    slug                text NOT NULL,
    name                text NOT NULL,
    kind                text NOT NULL CHECK (kind IN ('function', 'agent', 'site', 'bucket')),
    resource_id         uuid NOT NULL,
    resource_created_at timestamptz NOT NULL,
    placement_id        uuid NOT NULL,
    placed_at           timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (tenant_id, component_id),
    UNIQUE (tenant_id, project_id, slug),
    UNIQUE (tenant_id, kind, resource_id),
    UNIQUE (tenant_id, placement_id),
    UNIQUE (tenant_id, project_id, environment_id, kind, resource_id),
    FOREIGN KEY (tenant_id, project_id, environment_id)
        REFERENCES hosting_environments (tenant_id, project_id, id) ON DELETE CASCADE
);

-- RESTRICT prevents a grouping delete from orphaning a bucket or its blobs.
CREATE TABLE hosting_buckets (
    tenant_id        text NOT NULL,
    project_id       text NOT NULL,
    environment_id   text NOT NULL,
    kind             text NOT NULL DEFAULT 'bucket' CHECK (kind = 'bucket'),
    id               uuid NOT NULL,
    cell_id          text NOT NULL CHECK (cell_id <> ''),
    created_by       text NOT NULL,
    created_at       timestamptz NOT NULL,
    state            text NOT NULL DEFAULT 'ready' CHECK (state IN ('ready', 'closing')),
    bytes            bigint NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    objects          bigint NOT NULL DEFAULT 0 CHECK (objects >= 0),
    reserved_bytes   bigint NOT NULL DEFAULT 0 CHECK (reserved_bytes >= 0),
    reserved_objects bigint NOT NULL DEFAULT 0 CHECK (reserved_objects >= 0),
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, project_id, environment_id, id),
    FOREIGN KEY (tenant_id, project_id, environment_id, kind, id)
        REFERENCES hosting_product_placements (tenant_id, project_id, environment_id, kind, resource_id)
        ON DELETE RESTRICT
);

-- This fence deliberately outlives the shared request receipt and the bucket.
CREATE TABLE hosting_bucket_creates (
    tenant_id      text NOT NULL,
    project_id     text NOT NULL,
    environment_id text NOT NULL,
    actor_id       text NOT NULL,
    request_id     uuid NOT NULL,
    bucket_id      uuid NOT NULL,
    component_id   text NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT statement_timestamp(),
    deleted_at     timestamptz,
    PRIMARY KEY (tenant_id, request_id),
    UNIQUE (tenant_id, project_id, environment_id, bucket_id),
    FOREIGN KEY (tenant_id, project_id, environment_id)
        REFERENCES hosting_environments (tenant_id, project_id, id) ON DELETE CASCADE
);

CREATE TABLE hosting_bucket_objects (
    tenant_id       text NOT NULL,
    project_id      text NOT NULL,
    environment_id  text NOT NULL,
    bucket_id       uuid NOT NULL,
    id              uuid NOT NULL,
    logical_key     text COLLATE "C",
    size_bytes      bigint NOT NULL CHECK (size_bytes BETWEEN 0 AND 16777216),
    sha256          bytea,
    state           text NOT NULL CHECK (state IN ('uploading', 'ready', 'aborting', 'deleting', 'deleted')),
    request_id      uuid NOT NULL,
    writer_id       text NOT NULL CHECK (writer_id <> ''),
    membership_id   text NOT NULL CHECK (membership_id <> ''),
    lease_id        uuid,
    lease_until     timestamptz,
    retry_at        timestamptz,
    attempts        integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    created_at      timestamptz NOT NULL DEFAULT statement_timestamp(),
    changed_at      timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (tenant_id, bucket_id, id),
    UNIQUE (tenant_id, bucket_id, writer_id, request_id),
    FOREIGN KEY (tenant_id, project_id, environment_id, bucket_id)
        REFERENCES hosting_buckets (tenant_id, project_id, environment_id, id) ON DELETE RESTRICT,
    CHECK (lease_id IS NULL OR lease_until IS NOT NULL),
    CHECK (state <> 'ready' OR (lease_id IS NULL AND lease_until IS NULL AND retry_at IS NULL)),
    CHECK (state IN ('ready', 'deleted') OR retry_at IS NOT NULL),
    CHECK (state <> 'uploading' OR lease_until IS NOT NULL),
    -- Compact tombstones retain idempotency without retaining filenames or hashes.
    CHECK ((state = 'deleted' AND logical_key IS NULL AND sha256 IS NULL)
        OR (state <> 'deleted' AND logical_key IS NOT NULL AND octet_length(logical_key) BETWEEN 1 AND 512
            AND sha256 IS NOT NULL AND octet_length(sha256) = 32))
);

CREATE UNIQUE INDEX hosting_bucket_live_key
    ON hosting_bucket_objects (tenant_id, bucket_id, logical_key)
    WHERE state <> 'deleted';
CREATE INDEX hosting_bucket_ready_files
    ON hosting_bucket_objects (tenant_id, bucket_id, logical_key, id)
    WHERE state = 'ready';
CREATE INDEX hosting_bucket_pending_removal
    ON hosting_bucket_objects (tenant_id, bucket_id)
    WHERE state = 'deleting';
CREATE INDEX hosting_bucket_cleanup_due
    ON hosting_bucket_objects (tenant_id, retry_at, bucket_id, id)
    WHERE retry_at IS NOT NULL;

-- Ordinary Storage only shares object_storage_usage with these buckets.
CREATE TABLE hosting_bucket_usage (
    tenant_id        text PRIMARY KEY CHECK (tenant_id <> ''),
    bytes            bigint NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    objects          bigint NOT NULL DEFAULT 0 CHECK (objects >= 0),
    reserved_bytes   bigint NOT NULL DEFAULT 0 CHECK (reserved_bytes >= 0),
    reserved_objects bigint NOT NULL DEFAULT 0 CHECK (reserved_objects >= 0),
    updated_at       timestamptz NOT NULL DEFAULT statement_timestamp()
);
