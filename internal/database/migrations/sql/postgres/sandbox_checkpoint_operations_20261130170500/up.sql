-- Recovery operations have independent identities so retrying a request cannot
-- allocate another child or charge for the same successful work twice.
CREATE TABLE IF NOT EXISTS sandbox_checkpoint_operations (
    id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    instance_id TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL,
    request_sha256 TEXT NOT NULL CHECK (length(request_sha256) = 64),
    kind TEXT NOT NULL CHECK (kind IN ('filesystem_fork', 'capture', 'restore')),
    source_sandbox_id TEXT NOT NULL,
    source_incarnation TEXT NOT NULL,
    source_run_id TEXT NOT NULL,
    child_sandbox_id TEXT,
    state TEXT NOT NULL DEFAULT 'queued',
    fencing_epoch BIGINT NOT NULL DEFAULT 0,
    lease_owner TEXT,
    lease_expires_at TIMESTAMPTZ,
    reserved_bytes BIGINT NOT NULL DEFAULT 0 CHECK (reserved_bytes >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, instance_id, idempotency_key)
);
CREATE INDEX IF NOT EXISTS sandbox_checkpoint_operations_source
ON sandbox_checkpoint_operations (tenant_id, source_sandbox_id);

-- Shadow usage only. There is deliberately no Stripe product or debit hook.
CREATE TABLE IF NOT EXISTS sandbox_recovery_usage (
    operation_id TEXT NOT NULL,
    tenant_id TEXT NOT NULL,
    meter TEXT NOT NULL CHECK (meter IN ('retained_byte_seconds', 'materialized_bytes', 'restored_bytes', 'scanned_bytes')),
    quantity BIGINT NOT NULL CHECK (quantity >= 0),
    price_version TEXT NOT NULL,
    shadow BOOLEAN NOT NULL DEFAULT TRUE CHECK (shadow),
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (operation_id, meter)
);
