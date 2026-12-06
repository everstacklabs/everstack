-- Sandbox log history (docs/design/sandbox-log-history.md).
-- One row per captured line. tenant_id is always stamped by the gateway from
-- its own sandbox record, never taken from a request or the guest.
-- expires_at is fixed at write time from the tenant's plan
-- (SANDBOX_LOG_RETENTION_DAYS), so a plan change never rewrites old rows.
-- Partitioning by expiry day lets TTL drop whole partitions.
CREATE TABLE IF NOT EXISTS sandbox_logs (
    tenant_id String,
    sandbox_id String,
    session_id String,
    ts DateTime64(9) CODEC(Delta(8), ZSTD(1)),
    block_id String,
    seq UInt32,
    stream LowCardinality(String),
    source LowCardinality(String),
    command String CODEC(ZSTD(3)),
    exit_code Nullable(Int32),
    level LowCardinality(String),
    line String CODEC(ZSTD(3)),
    ingested_at DateTime64(6),
    expires_at DateTime,
    INDEX idx_line line TYPE tokenbf_v1(32768, 3, 0) GRANULARITY 1
) ENGINE = MergeTree()
PARTITION BY toDate(expires_at)
ORDER BY (tenant_id, sandbox_id, ts, block_id, seq)
TTL expires_at
SETTINGS index_granularity = 8192, ttl_only_drop_parts = 1;
