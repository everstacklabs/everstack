-- Per-sandbox traffic counts for the console's Network page. One row per
-- (sandbox, direction, target, outcome): inbound rows count requests to an
-- exposed port by status class; outbound rows count host lookups by whether
-- they were allowed. Counts are added in batches, never one row per request.
CREATE TABLE IF NOT EXISTS sandbox_traffic (
    tenant_id   VARCHAR(255) NOT NULL,
    sandbox_id  VARCHAR(255) NOT NULL,
    direction   VARCHAR(8)   NOT NULL,
    target      VARCHAR(255) NOT NULL,
    outcome     VARCHAR(16)  NOT NULL,
    count       BIGINT       NOT NULL DEFAULT 0,
    first_seen  TIMESTAMPTZ  NOT NULL,
    last_seen   TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (tenant_id, sandbox_id, direction, target, outcome)
);
