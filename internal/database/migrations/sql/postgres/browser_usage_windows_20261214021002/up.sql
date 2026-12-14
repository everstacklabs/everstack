-- Old finalized leases retain their stored charge. New leases pin the rate,
-- increment and minimum at allocation so another replica can finish them.
ALTER TABLE browser_usage_windows
    ADD COLUMN IF NOT EXISTS cost_micros_per_hour BIGINT CHECK (cost_micros_per_hour > 0),
    ADD COLUMN IF NOT EXISTS increment_seconds BIGINT CHECK (increment_seconds > 0),
    ADD COLUMN IF NOT EXISTS minimum_seconds BIGINT CHECK (minimum_seconds >= increment_seconds);

COMMENT ON COLUMN browser_usage_windows.cost_micros IS
    'Single-session price rounded up in microdollars. For priced windows the cumulative meter rounds only after summing billable seconds by rate.';
