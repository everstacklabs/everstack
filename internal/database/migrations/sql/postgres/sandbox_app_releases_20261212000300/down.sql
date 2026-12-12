DROP TABLE sandbox_app_targets, sandbox_app_releases;
ALTER TABLE sandbox_apps DROP COLUMN active_release, DROP COLUMN pending_release,
    DROP COLUMN next_check, DROP COLUMN lease, DROP COLUMN lease_until,
    DROP COLUMN last_scale, DROP COLUMN custom_domain, DROP COLUMN verified_until;
