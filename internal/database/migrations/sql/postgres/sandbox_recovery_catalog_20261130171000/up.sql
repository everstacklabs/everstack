ALTER TABLE sandbox_checkpoint_operations
 ADD COLUMN source_backend_run_id TEXT NOT NULL DEFAULT '',
 ADD COLUMN details JSONB NOT NULL DEFAULT '{}',
 ADD COLUMN retention_seconds BIGINT NOT NULL DEFAULT 86400,
 ADD COLUMN max_scan_bytes BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN scanned_bytes BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN attempts INT NOT NULL DEFAULT 0,
 ADD COLUMN next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 ADD COLUMN error_code TEXT NOT NULL DEFAULT '',
 ADD COLUMN objects_deleted_at TIMESTAMPTZ,
 ADD COLUMN checkpoint_id TEXT,
 ADD COLUMN placement_target TEXT NOT NULL DEFAULT '',
 ADD COLUMN work_byte_limit BIGINT NOT NULL DEFAULT 0,
 ADD COLUMN organization_key TEXT NOT NULL DEFAULT '',
 ADD COLUMN accounting_tenants TEXT[] NOT NULL DEFAULT '{}';
CREATE INDEX sandbox_checkpoint_operations_due ON sandbox_checkpoint_operations(next_attempt_at)
 WHERE kind='capture' AND state IN ('queued','capturing');

CREATE TABLE sandbox_checkpoints (
 id TEXT PRIMARY KEY,
 tenant_id TEXT NOT NULL,
 instance_id TEXT NOT NULL DEFAULT '',
 source_sandbox_id TEXT NOT NULL,
 source_incarnation TEXT NOT NULL,
 source_run_id TEXT NOT NULL,
 manifest JSONB NOT NULL,
 source_config JSONB NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 expires_at TIMESTAMPTZ NOT NULL,
 deleted_at TIMESTAMPTZ,
 objects_deleted_at TIMESTAMPTZ,
 UNIQUE(tenant_id,id)
);
CREATE INDEX sandbox_checkpoints_owner ON sandbox_checkpoints(tenant_id,instance_id,expires_at);

CREATE TABLE sandbox_checkpoint_chunks (
 tenant_id TEXT NOT NULL,
 sha256 TEXT NOT NULL CHECK (length(sha256)=64),
 encoded_sha256 TEXT NOT NULL CHECK (length(encoded_sha256)=64),
 logical_bytes BIGINT NOT NULL CHECK (logical_bytes>0),
 stored_bytes BIGINT NOT NULL CHECK (stored_bytes>0),
 created_by TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 PRIMARY KEY(tenant_id,sha256)
);
CREATE TABLE sandbox_checkpoint_chunk_refs (
 tenant_id TEXT NOT NULL,
 checkpoint_id TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 PRIMARY KEY(tenant_id,checkpoint_id,sha256),
 FOREIGN KEY(tenant_id,checkpoint_id) REFERENCES sandbox_checkpoints(tenant_id,id),
 FOREIGN KEY(tenant_id,sha256) REFERENCES sandbox_checkpoint_chunks(tenant_id,sha256)
);
CREATE TABLE sandbox_checkpoint_chunk_claims (
 operation_id TEXT NOT NULL REFERENCES sandbox_checkpoint_operations(id),
 tenant_id TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 PRIMARY KEY(operation_id,tenant_id,sha256),
 FOREIGN KEY(tenant_id,sha256) REFERENCES sandbox_checkpoint_chunks(tenant_id,sha256)
);
CREATE TABLE sandbox_backup_policies (
 tenant_id TEXT NOT NULL,
 instance_id TEXT NOT NULL DEFAULT '',
 sandbox_id TEXT NOT NULL,
 policy JSONB NOT NULL,
 price_version TEXT NOT NULL,
 next_capture_at TIMESTAMPTZ,
 claim_until TIMESTAMPTZ,
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 last_error TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(tenant_id,instance_id,sandbox_id)
);

-- A pending restore pins its point until the lifecycle transaction commits
-- successful creation or a terminal failure. Parent deletion cannot remove it.
CREATE INDEX sandbox_checkpoint_operations_restore_ref ON sandbox_checkpoint_operations(checkpoint_id)
 WHERE kind='restore';
ALTER TABLE sandbox_checkpoint_chunks ADD COLUMN retained_since TIMESTAMPTZ, ADD COLUMN materialized_by TEXT NOT NULL DEFAULT '';
CREATE TABLE sandbox_recovery_storage_intervals (
 tenant_id TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 started_at TIMESTAMPTZ NOT NULL,
 ended_at TIMESTAMPTZ NOT NULL,
 stored_bytes BIGINT NOT NULL,
 CHECK(ended_at>=started_at),
 PRIMARY KEY(tenant_id,sha256,started_at)
);
CREATE INDEX sandbox_recovery_storage_intervals_time ON sandbox_recovery_storage_intervals(tenant_id,ended_at);

-- Customer retention history survives physical GC. Usage unions overlapping
-- point intervals for each chunk and ends at deletion/expiry, even while an
-- internal restore pin or provider outage delays physical deletion.
CREATE TABLE sandbox_recovery_retention_refs (
 tenant_id TEXT NOT NULL,
 checkpoint_id TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 stored_bytes BIGINT NOT NULL CHECK(stored_bytes>0),
 PRIMARY KEY(tenant_id,checkpoint_id,sha256),
 FOREIGN KEY(tenant_id,checkpoint_id) REFERENCES sandbox_checkpoints(tenant_id,id)
);
