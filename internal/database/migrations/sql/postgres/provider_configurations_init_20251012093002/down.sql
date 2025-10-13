-- Drop indexes
DROP INDEX IF EXISTS everstack.idx_provider_configurations_is_active;
DROP INDEX IF EXISTS everstack.idx_provider_configurations_provider_name;

-- Drop table
DROP TABLE IF EXISTS everstack.provider_configurations;

