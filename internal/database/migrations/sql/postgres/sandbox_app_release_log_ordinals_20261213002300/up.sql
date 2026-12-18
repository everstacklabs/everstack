-- Existing logs start their ordinal at the first retained line.
ALTER TABLE sandbox_app_releases ADD COLUMN log_lines_pruned bigint NOT NULL DEFAULT 0;

-- Remember trimmed prefixes even when an older gateway is still writing.
-- A release deleted by history retention has no remaining row to update.
CREATE FUNCTION count_pruned_sandbox_app_release_logs() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE sandbox_app_releases r
    SET log_lines_pruned = r.log_lines_pruned + trimmed.lines
    FROM (SELECT release_id, count(*) AS lines FROM deleted_lines GROUP BY release_id) trimmed
    WHERE r.id = trimmed.release_id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER sandbox_app_release_log_prune_count
AFTER DELETE ON sandbox_app_release_logs
REFERENCING OLD TABLE AS deleted_lines
FOR EACH STATEMENT EXECUTE FUNCTION count_pruned_sandbox_app_release_logs();
