-- Stop observers and drain the collector before discarding usage history.
SET LOCAL lock_timeout = '5s';
DROP TABLE hosting_usage_periods;
DROP TABLE hosting_usage_entries;
DROP TABLE hosting_usage_readings;
DROP TABLE hosting_usage_builds;
DROP TABLE hosting_usage_allocations;
DROP TABLE hosting_usage_bindings;
