-- One workload per service. Applications never own the data volume.
CREATE TABLE sandbox_app_services (
    id text PRIMARY KEY,
    tenant_id text NOT NULL CHECK (tenant_id <> ''),
    kind text NOT NULL CHECK (kind IN ('postgres','redis')),
    name text NOT NULL CHECK (name ~ '^[a-z][a-z0-9-]{0,46}[a-z0-9]$'),
    credential text NOT NULL CHECK (credential <> ''),
    -- Commit the storage identity before the first workload can start.
    volume_uid text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'provisioning'
        CHECK (status IN ('provisioning','ready','suspending','suspended','retiring','retained','purging','error','storage_error')),
    CHECK (status <> 'ready' OR volume_uid <> ''),
    next_check timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    purge_after timestamptz,
    UNIQUE (tenant_id, name),
    UNIQUE (tenant_id, id, kind)
);
CREATE INDEX sandbox_app_services_due ON sandbox_app_services(tenant_id,next_check);
CREATE UNIQUE INDEX sandbox_app_service_volume ON sandbox_app_services(volume_uid) WHERE volume_uid <> '';

-- Relational references cover both the saved variables and a different
-- version still serving traffic. A retired version cascades only its links.
ALTER TABLE sandbox_app_environments ADD UNIQUE(tenant_id,app_label,version);
CREATE TABLE sandbox_app_environment_services (
    tenant_id text NOT NULL,
    app_label text NOT NULL,
    version text NOT NULL,
    kind text NOT NULL,
    service_id text NOT NULL,
    PRIMARY KEY (tenant_id,app_label,version,kind),
    FOREIGN KEY (tenant_id,app_label,version)
        REFERENCES sandbox_app_environments(tenant_id,app_label,version) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id,service_id,kind)
        REFERENCES sandbox_app_services(tenant_id,id,kind) ON DELETE RESTRICT
);
CREATE INDEX sandbox_app_service_links ON sandbox_app_environment_services(tenant_id,service_id);

-- Exact boot identities are written only after the runner accepts a secret
-- installation. Empty target run IDs during recovery never authorize a link.
CREATE TABLE sandbox_app_link_targets (
    tenant_id text NOT NULL,
    app_label text NOT NULL,
    version text NOT NULL,
    release_id text NOT NULL REFERENCES sandbox_app_releases(id) ON DELETE CASCADE,
    sandbox_id varchar(255) NOT NULL REFERENCES sandbox_instances(id) ON DELETE CASCADE,
    incarnation text NOT NULL CHECK (incarnation <> ''),
    workspace_run_id text NOT NULL CHECK (workspace_run_id <> ''),
    backend_tenant text NOT NULL CHECK (backend_tenant <> ''),
    owner_run_id text NOT NULL CHECK (owner_run_id <> ''),
    lease text NOT NULL CHECK (lease <> ''),
    session_id text,
    ready_until timestamptz,
    PRIMARY KEY (release_id,sandbox_id),
    FOREIGN KEY (tenant_id,app_label,version)
        REFERENCES sandbox_app_environments(tenant_id,app_label,version) ON DELETE CASCADE
);
CREATE INDEX sandbox_app_link_tenant ON sandbox_app_link_targets(tenant_id);
