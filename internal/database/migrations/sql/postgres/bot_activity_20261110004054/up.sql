ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS rate_limit_rpm INTEGER NULL CHECK (rate_limit_rpm BETWEEN 1 AND 100000);

-- No foreign key: deployed api_keys.id columns may be UUID or TEXT.
CREATE TABLE IF NOT EXISTS api_key_activity_daily (
    tenant_id TEXT NOT NULL,
    api_key_id TEXT NOT NULL,
    day DATE NOT NULL,
    surface TEXT NOT NULL,
    calls BIGINT NOT NULL,
    PRIMARY KEY (api_key_id, day, surface)
);
CREATE INDEX IF NOT EXISTS idx_api_key_activity_daily_tenant_day ON api_key_activity_daily (tenant_id, day);
