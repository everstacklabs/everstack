SET LOCAL lock_timeout = '5s';

-- 15 minute buckets keyed by resource, not placement, so a move keeps the
-- history. A bucket that was never computed is a gap, never a zero.
CREATE TABLE hosting_resource_series (
    tenant_id   text NOT NULL,
    kind        text NOT NULL,
    resource_id text NOT NULL,
    metric      text NOT NULL CHECK (metric IN ('requests','failed_requests','calls','failed_calls','connections')),
    bucket      timestamptz NOT NULL,
    value       double precision NOT NULL,
    PRIMARY KEY (tenant_id, kind, resource_id, metric, bucket)
);
CREATE INDEX hosting_series_expiry ON hosting_resource_series (bucket);

CREATE TABLE hosting_series_watermarks (
    tenant_id text NOT NULL,
    source    text NOT NULL,
    through   timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, source)
);
