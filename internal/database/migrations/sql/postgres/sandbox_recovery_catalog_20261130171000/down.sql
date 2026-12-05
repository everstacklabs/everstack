DROP TABLE IF EXISTS sandbox_recovery_retention_refs;
DROP TABLE IF EXISTS sandbox_recovery_storage_intervals;
DROP INDEX IF EXISTS sandbox_checkpoint_operations_restore_ref;
DROP TABLE IF EXISTS sandbox_backup_policies;
DROP TABLE IF EXISTS sandbox_checkpoint_chunk_claims;
DROP TABLE IF EXISTS sandbox_checkpoint_chunk_refs;
DROP TABLE IF EXISTS sandbox_checkpoint_chunks;
DROP TABLE IF EXISTS sandbox_checkpoints;
DROP INDEX IF EXISTS sandbox_checkpoint_operations_due;
ALTER TABLE sandbox_checkpoint_operations
 DROP COLUMN source_backend_run_id, DROP COLUMN details,
 DROP COLUMN retention_seconds, DROP COLUMN max_scan_bytes,
 DROP COLUMN scanned_bytes, DROP COLUMN attempts,
 DROP COLUMN next_attempt_at, DROP COLUMN error_code, DROP COLUMN objects_deleted_at, DROP COLUMN checkpoint_id, DROP COLUMN placement_target, DROP COLUMN work_byte_limit, DROP COLUMN organization_key, DROP COLUMN accounting_tenants;
