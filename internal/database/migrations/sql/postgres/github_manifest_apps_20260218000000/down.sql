DROP INDEX IF EXISTS idx_github_installations_app;

ALTER TABLE everstack.github_app_installations
    DROP COLUMN IF EXISTS github_app_id;

DROP TABLE IF EXISTS everstack.github_manifest_sessions;
DROP TABLE IF EXISTS everstack.github_apps;
