-- Rollback for the placement interval triggers. Not a live migration: if it
-- is ever needed, copy it to
-- internal/database/migrations/sql/postgres/hosting_placement_intervals_off_<ts>/up.sql
-- with a timestamp later than the newest migration, plus an empty down.sql.
-- Readers then clip every open interval at verified_through, which only
-- loses history. The marker trigger stays on: without it a private copy
-- whose interval is open at switch-off could lose its marker unflagged.
SET LOCAL lock_timeout = '5s';

ALTER TABLE hosting_placements DISABLE TRIGGER hosting_intervals_placement;
ALTER TABLE hosting_product_placements DISABLE TRIGGER hosting_intervals_product;
ALTER TABLE sandbox_app_targets DISABLE TRIGGER hosting_intervals_target;
ALTER TABLE sandbox_instances DISABLE TRIGGER hosting_intervals_machine;
ALTER TABLE sandbox_instances DISABLE TRIGGER hosting_intervals_machine_delete;
