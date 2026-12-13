-- A project names a contiguous sequence of immutable source revisions.
-- Both foreign keys include the instance owner, even though IDs are random.
CREATE TABLE IF NOT EXISTS sandbox_coding_projects (
    id text PRIMARY KEY,
    tenant_id text NOT NULL,
    name text NOT NULL,
    head integer NOT NULL CHECK (head > 0),
    UNIQUE (tenant_id, id)
);
CREATE TABLE IF NOT EXISTS sandbox_coding_versions (
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    version integer NOT NULL CHECK (version > 0),
    digest text NOT NULL,
    runner text NOT NULL,
    test_path text NOT NULL,
    files jsonb NOT NULL,
    request_id text NOT NULL,
    fingerprint text NOT NULL,
    saved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, project_id, version),
    FOREIGN KEY (tenant_id, project_id) REFERENCES sandbox_coding_projects(tenant_id, id) ON DELETE CASCADE,
    UNIQUE (tenant_id, request_id)
);
-- One row serializes the bounded task transcript, steering requests and
-- review decision. A lost worker cannot be silently retried or rebilled.
CREATE TABLE IF NOT EXISTS sandbox_coding_tasks (
    tenant_id text NOT NULL,
    project_id text NOT NULL,
    id text NOT NULL,
    base_version integer NOT NULL,
    request_id text NOT NULL,
    fingerprint text NOT NULL,
    status text NOT NULL CHECK (status IN ('running','cancelling','cancelled','interrupted','failed','passed','accepted')),
    model text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    lease_until timestamptz NOT NULL,
    finished_at timestamptz,
    transcript jsonb NOT NULL,
    PRIMARY KEY (tenant_id, project_id, id),
    FOREIGN KEY (tenant_id, project_id, base_version) REFERENCES sandbox_coding_versions(tenant_id, project_id, version) ON DELETE CASCADE,
    UNIQUE (tenant_id, project_id, request_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS sandbox_coding_one_active
    ON sandbox_coding_tasks(tenant_id, project_id) WHERE status IN ('running','cancelling');
CREATE INDEX IF NOT EXISTS sandbox_coding_history
    ON sandbox_coding_tasks(tenant_id, project_id, created_at DESC, id DESC);
