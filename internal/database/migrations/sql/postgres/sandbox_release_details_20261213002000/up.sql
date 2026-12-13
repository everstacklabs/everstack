ALTER TABLE sandbox_apps ADD COLUMN port_release text;

ALTER TABLE sandbox_app_releases
    ADD COLUMN created_by text NOT NULL DEFAULT '',
    ADD COLUMN started_at timestamptz,
    ADD COLUMN checkout_at timestamptz,
    ADD COLUMN build_at timestamptz,
    ADD COLUMN readiness_at timestamptz,
    ADD COLUMN live_at timestamptz,
    ADD COLUMN finished_at timestamptz,
    ADD COLUMN commit_message text NOT NULL DEFAULT '',
    ADD COLUMN commit_author text NOT NULL DEFAULT '';

DROP INDEX sandbox_app_history_idx;
CREATE INDEX sandbox_app_history_idx ON sandbox_app_releases(app_label, created_at DESC, id DESC);
