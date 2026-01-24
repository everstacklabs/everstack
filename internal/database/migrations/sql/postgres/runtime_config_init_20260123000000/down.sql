-- Drop runtime_config table and related indexes

DROP INDEX IF EXISTS everstack.idx_runtime_config_section;
DROP TABLE IF EXISTS everstack.runtime_config;
