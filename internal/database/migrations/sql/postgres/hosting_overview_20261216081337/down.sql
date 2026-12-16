SET LOCAL lock_timeout = '5s';

DROP TABLE hosting_request_minutes, hosting_issue_occurrences, hosting_activity;
ALTER TABLE hosting_placements DROP COLUMN placement_id, DROP COLUMN placed_at;
