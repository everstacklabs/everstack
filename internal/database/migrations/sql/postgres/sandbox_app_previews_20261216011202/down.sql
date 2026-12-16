SET LOCAL lock_timeout = '5s';

DROP TRIGGER sandbox_app_previews_deleted ON sandbox_instances;
DROP TRIGGER sandbox_app_previews_unpublished ON sandbox_apps;
DROP FUNCTION discard_sandbox_app_previews();
DROP TABLE sandbox_app_preview_leases, sandbox_app_preview_turns, sandbox_app_previews;
