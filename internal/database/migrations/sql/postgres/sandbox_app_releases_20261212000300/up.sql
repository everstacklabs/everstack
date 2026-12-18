ALTER TABLE sandbox_apps
    ADD COLUMN active_release text,
    ADD COLUMN pending_release text,
    ADD COLUMN next_check timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN lease text,
    ADD COLUMN lease_until timestamptz,
    ADD COLUMN last_scale timestamptz,
    ADD COLUMN custom_domain text,
    ADD COLUMN verified_until timestamptz;
CREATE UNIQUE INDEX sandbox_apps_domain_idx ON sandbox_apps (custom_domain) WHERE custom_domain IS NOT NULL;
CREATE INDEX sandbox_apps_due_idx ON sandbox_apps (next_check) WHERE pending_release IS NOT NULL OR active_release IS NOT NULL;

CREATE TABLE sandbox_app_releases (
    id text PRIMARY KEY,
    app_label text NOT NULL REFERENCES sandbox_apps(label) ON DELETE CASCADE,
    spec jsonb NOT NULL,
    commit_sha text NOT NULL DEFAULT '',
    state text NOT NULL CHECK (state IN ('queued','building','live','failed','retired')),
    detail text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sandbox_app_history_idx ON sandbox_app_releases(app_label, created_at DESC);

CREATE TABLE sandbox_app_targets (
    sandbox_id text PRIMARY KEY REFERENCES sandbox_instances(id) ON DELETE CASCADE,
    release_id text NOT NULL REFERENCES sandbox_app_releases(id) ON DELETE CASCADE,
    incarnation text NOT NULL,
    run_id text NOT NULL DEFAULT '',
    position int NOT NULL,
    wanted boolean NOT NULL,
    ready_until timestamptz,
    next_probe timestamptz NOT NULL DEFAULT now(),
    detail text NOT NULL DEFAULT '',
    UNIQUE(release_id,position)
);
CREATE INDEX sandbox_app_probes_idx ON sandbox_app_targets (next_probe) WHERE wanted AND ready_until IS NOT NULL;
