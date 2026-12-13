-- Only the hash of a principal-bound, short-lived random token is stored.
-- A new workspace run invalidates a control lease even if its TTL remains.
CREATE TABLE IF NOT EXISTS sandbox_desktop_controls (
    sandbox_id varchar(255) PRIMARY KEY REFERENCES sandbox_instances(id) ON DELETE CASCADE,
    tenant_id text NOT NULL,
    run_id text NOT NULL,
    holder bytea NOT NULL CHECK (octet_length(holder) = 32),
    expires_at timestamptz NOT NULL
);
