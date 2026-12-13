DELETE FROM sandbox_app_releases WHERE COALESCE(spec->>'start','')='';

DROP INDEX sandbox_app_history_idx;
CREATE INDEX sandbox_app_history_idx ON sandbox_app_releases(app_label, created_at DESC);

ALTER TABLE sandbox_app_releases
    DROP COLUMN commit_author,
    DROP COLUMN commit_message,
    DROP COLUMN finished_at,
    DROP COLUMN live_at,
    DROP COLUMN readiness_at,
    DROP COLUMN build_at,
    DROP COLUMN checkout_at,
    DROP COLUMN started_at,
    DROP COLUMN created_by;

ALTER TABLE sandbox_apps DROP COLUMN port_release;
