-- The latest saved configuration and the environment of a still-serving
-- release may differ. Never copy either payload into release history.
ALTER TABLE sandbox_apps ADD UNIQUE (tenant_id, label);
CREATE TABLE sandbox_app_environments (
    app_label text NOT NULL,
    tenant_id text NOT NULL,
    version text NOT NULL,
    ciphertext text NOT NULL CHECK (ciphertext <> ''),
    is_current boolean NOT NULL,
    PRIMARY KEY (app_label, version),
    FOREIGN KEY (tenant_id, app_label) REFERENCES sandbox_apps(tenant_id, label) ON DELETE CASCADE
);

CREATE UNIQUE INDEX sandbox_app_current_environment
    ON sandbox_app_environments(app_label) WHERE is_current;

-- VM administrators can inspect runtime environments. Keep the role check
-- for the whole sandbox incarnation, even after a release is retired.
CREATE TABLE sandbox_app_private_machines (
    sandbox_id varchar(255) NOT NULL REFERENCES sandbox_instances(id) ON DELETE CASCADE,
    incarnation text NOT NULL,
    tenant_id text NOT NULL,
    PRIMARY KEY (sandbox_id, incarnation)
);

-- Record the exact runner boot before transferring a file. Cleanup must
-- survive unpublish, release history pruning and loss of the app origin.
-- No credentials or other environment contents belong here.
CREATE TABLE sandbox_app_runtime_units (
    tenant_id text NOT NULL,
    app_label text NOT NULL,
    release_id text NOT NULL,
    sandbox_id varchar(255) NOT NULL,
    incarnation text NOT NULL,
    workspace_run_id text NOT NULL,
    backend_tenant text NOT NULL,
    owner_run_id text NOT NULL,
    lease text NOT NULL,
    cleanup boolean NOT NULL DEFAULT false,
    next_check timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (release_id, sandbox_id, owner_run_id)
);
CREATE INDEX sandbox_app_runtime_due ON sandbox_app_runtime_units(next_check);
