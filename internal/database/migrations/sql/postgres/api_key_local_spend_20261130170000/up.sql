-- Self-hosted budgets are local to the gateway DB, independent of Cloud billing.
-- No FK: deployed api_keys.id columns can be UUID or TEXT, and usage survives
-- key revocation and projection rebuilds.
CREATE TABLE IF NOT EXISTS api_key_local_spend_limits (
    tenant_id TEXT NOT NULL,
    api_key_id TEXT NOT NULL,
    daily_micros BIGINT NOT NULL DEFAULT 0 CHECK (daily_micros >= 0),
    monthly_micros BIGINT NOT NULL DEFAULT 0 CHECK (monthly_micros >= 0),
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, api_key_id)
);
CREATE TABLE IF NOT EXISTS api_key_local_spend_attempts (
    id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    api_key_id TEXT NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    reserved_micros BIGINT NOT NULL CHECK (reserved_micros >= 0),
    cost_micros BIGINT CHECK (cost_micros >= 0),
    input_tokens BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    unpriced BOOLEAN NOT NULL DEFAULT false,
    settled_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS api_key_local_spend_window ON api_key_local_spend_attempts (tenant_id, api_key_id, started_at);

-- Transactional daily counters bound each admission read to at most 31 rows.
-- The attempt ledger still provides idempotent settlement and durable holds.
CREATE TABLE IF NOT EXISTS api_key_local_spend_daily (
    tenant_id TEXT NOT NULL,
    api_key_id TEXT NOT NULL,
    day DATE NOT NULL,
    spent_micros BIGINT NOT NULL DEFAULT 0 CHECK (spent_micros >= 0),
    pending_micros BIGINT NOT NULL DEFAULT 0 CHECK (pending_micros >= 0),
    input_tokens BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    attempts BIGINT NOT NULL DEFAULT 0,
    unpriced_attempts BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, api_key_id, day)
);
