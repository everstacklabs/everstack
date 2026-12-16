SET LOCAL lock_timeout = '5s';

-- A building replica does not yet have a sandbox_app_targets row.
CREATE INDEX hosting_pending_machines ON sandbox_app_releases
    USING gin ((spec->'Machines') jsonb_path_ops) WHERE state IN ('queued','building');

CREATE TABLE hosting_projects (
    id          text PRIMARY KEY,
    tenant_id   text NOT NULL CHECK (tenant_id <> ''),
    slug        text NOT NULL CHECK (slug ~ '^[a-z][a-z0-9-]{0,46}[a-z0-9]$'),
    name        text NOT NULL,
    github_installation_id bigint,
    github_repository_id   bigint,
    revision    bigint NOT NULL DEFAULT 1,
    created_by  text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((github_installation_id IS NULL) = (github_repository_id IS NULL)),
    UNIQUE (tenant_id, slug),
    UNIQUE (tenant_id, github_repository_id),
    UNIQUE (tenant_id, id)
);

CREATE TABLE hosting_environments (
    id          text PRIMARY KEY,
    tenant_id   text NOT NULL,
    project_id  text NOT NULL,
    slug        text NOT NULL,
    name        text NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('production','standing','preview')),
    branch      text NOT NULL DEFAULT '',
    expires_at  timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'preview') = (expires_at IS NOT NULL)),
    CHECK (kind <> 'preview' OR branch <> ''),
    UNIQUE (tenant_id, project_id, slug),
    UNIQUE (tenant_id, project_id, id),
    FOREIGN KEY (tenant_id, project_id) REFERENCES hosting_projects (tenant_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX hosting_one_production ON hosting_environments (project_id) WHERE kind = 'production';
CREATE UNIQUE INDEX hosting_one_preview_per_branch ON hosting_environments (project_id, branch) WHERE kind = 'preview';

CREATE TABLE hosting_components (
    id          text PRIMARY KEY,
    tenant_id   text NOT NULL,
    project_id  text NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('app','worker','sandbox','postgres','redis')),
    slug        text NOT NULL,
    name        text NOT NULL,
    UNIQUE (tenant_id, project_id, slug),
    UNIQUE (tenant_id, project_id, id, kind),
    FOREIGN KEY (tenant_id, project_id) REFERENCES hosting_projects (tenant_id, id) ON DELETE CASCADE
);

CREATE TABLE hosting_placements (
    tenant_id      text NOT NULL,
    project_id     text NOT NULL,
    environment_id text NOT NULL,
    component_id   text NOT NULL,
    kind           text NOT NULL,
    sandbox_id     varchar(255) UNIQUE REFERENCES sandbox_instances (id) ON DELETE CASCADE,
    incarnation    text,
    service_id     text UNIQUE,
    PRIMARY KEY (environment_id, component_id),
    CHECK ((kind IN ('app','worker','sandbox') AND sandbox_id IS NOT NULL AND incarnation <> '' AND incarnation IS NOT NULL AND service_id IS NULL)
        OR (kind IN ('postgres','redis') AND service_id IS NOT NULL AND sandbox_id IS NULL AND incarnation IS NULL)),
    FOREIGN KEY (tenant_id, project_id, environment_id)
        REFERENCES hosting_environments (tenant_id, project_id, id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, project_id, component_id, kind)
        REFERENCES hosting_components (tenant_id, project_id, id, kind) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, service_id, kind)
        REFERENCES sandbox_app_services (tenant_id, id, kind) ON DELETE CASCADE
);
