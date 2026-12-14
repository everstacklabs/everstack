-- One opening sample per live volume. Only sizes and per-volume hashes
-- identify the previous objects. No names or object contents are retained.
CREATE TABLE IF NOT EXISTS sandbox_volume_meter_state (
    volume_id VARCHAR(255) PRIMARY KEY REFERENCES sandbox_volumes(id) ON DELETE CASCADE,
    tenant_id VARCHAR(255) NOT NULL,
    measured_at TIMESTAMPTZ NOT NULL,
    rate_usd DOUBLE PRECISION NOT NULL CHECK (rate_usd >= 0 AND rate_usd < 'Infinity'),
    object_sizes JSONB NOT NULL CHECK (jsonb_typeof(object_sizes) = 'object')
);
