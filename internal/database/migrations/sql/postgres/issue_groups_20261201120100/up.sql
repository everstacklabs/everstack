-- issue_groups is the first-seen registry: one row per issue fingerprint
-- per tenant, inserted by the issues loop with ON CONFLICT DO NOTHING
-- RETURNING, so a fingerprint is "new" exactly once. It also remembers
-- first seen past the trace store's retention.
CREATE TABLE IF NOT EXISTS issue_groups (
    tenant_id TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    first_seen TIMESTAMPTZ NOT NULL,
    title TEXT NOT NULL DEFAULT '',
    signature TEXT NOT NULL DEFAULT '',
    -- When an issue.new alert was sent for it, if ever.
    first_notified_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, fingerprint)
);

-- issue_registry_tenants tracks how far the loop has read for a tenant.
-- No row, or a gap longer than the loop's lookback since scanned_to (the
-- tenant was skipped: gated, plan lookup down, loop stopped), means the
-- registry may be missing groups, so the loop re-seeds it from the trace
-- store's retention without notifying instead of calling them all new.
CREATE TABLE IF NOT EXISTS issue_registry_tenants (
    tenant_id TEXT PRIMARY KEY,
    seeded_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    scanned_to TIMESTAMPTZ NOT NULL
);
