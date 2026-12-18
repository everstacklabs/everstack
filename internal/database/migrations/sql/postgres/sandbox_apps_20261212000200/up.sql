-- One stable, explicit public route per sandbox. A new VM run must pass
-- readiness again. Reusing a sandbox ID cannot inherit the previous origin.
CREATE TABLE sandbox_apps (
    sandbox_id VARCHAR(255) PRIMARY KEY REFERENCES sandbox_instances(id) ON DELETE CASCADE,
    tenant_id VARCHAR(255) NOT NULL,
    incarnation TEXT NOT NULL,
    run_id TEXT NOT NULL,
    label TEXT UNIQUE NOT NULL,
    port INTEGER NOT NULL CHECK (port BETWEEN 1024 AND 65535 AND port <> 8080),
    health_path TEXT NOT NULL,
    keep_running BOOLEAN NOT NULL,
    published BOOLEAN NOT NULL,
    revision BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
