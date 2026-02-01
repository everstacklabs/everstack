-- Remove network configuration columns from functions table

DROP INDEX IF EXISTS everstack.idx_functions_network_mode;

ALTER TABLE everstack.functions
DROP COLUMN IF EXISTS network_mode;

ALTER TABLE everstack.functions
DROP COLUMN IF EXISTS allowed_hosts;

ALTER TABLE everstack.functions
DROP COLUMN IF EXISTS vcpus;
