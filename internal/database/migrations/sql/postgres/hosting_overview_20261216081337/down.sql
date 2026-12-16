SET LOCAL lock_timeout = '5s';

-- Rollback after activation needs manual deletion of the overview data.
-- Stop all writers first. See docs/runbooks/hosting-rollout.md.
DO $$
BEGIN
    LOCK TABLE hosting_placements, hosting_request_minutes, hosting_issue_occurrences, hosting_activity IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM hosting_request_minutes)
       OR EXISTS (SELECT 1 FROM hosting_issue_occurrences)
       OR EXISTS (SELECT 1 FROM hosting_activity) THEN
        RAISE EXCEPTION 'refusing to drop nonempty hosting overview tables';
    END IF;
    DROP TABLE hosting_request_minutes, hosting_issue_occurrences, hosting_activity;
    ALTER TABLE hosting_placements DROP COLUMN placement_id, DROP COLUMN placed_at;
END;
$$;
