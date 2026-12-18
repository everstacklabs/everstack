SET LOCAL lock_timeout = '5s';

-- A live release is itself the durable work item. Only the background
-- controller materializes attempts, never the publishing transaction.
-- Bounded, platform-owned PNGs share the release's transactional lifetime.
CREATE TABLE sandbox_app_previews (
    tenant_id text NOT NULL CHECK (tenant_id <> ''),
    sandbox_id text NOT NULL,
    incarnation text NOT NULL,
    release_id text NOT NULL REFERENCES sandbox_app_releases(id) ON DELETE CASCADE,
    attempts smallint NOT NULL CHECK (attempts BETWEEN 1 AND 3),
    retry_at timestamptz NOT NULL,
    screenshot bytea CHECK (octet_length(screenshot) BETWEEN 1 AND 1048576),
    icon bytea CHECK (octet_length(icon) BETWEEN 1 AND 65536),
    CHECK (icon IS NULL OR screenshot IS NOT NULL),
    PRIMARY KEY (tenant_id, sandbox_id, incarnation, release_id),
    UNIQUE (release_id)
);

-- A keyset scan of stored pictures skips empty and exhausted jobs.
CREATE INDEX sandbox_app_previews_retained ON sandbox_app_previews (tenant_id, release_id)
    WHERE screenshot IS NOT NULL;

-- Whose turn it is. Separate from the pictures, whose rows unpublishing
-- deletes, so republishing cannot put an instance back at the front.
CREATE TABLE sandbox_app_preview_turns (
    tenant_id text PRIMARY KEY CHECK (tenant_id <> ''),
    claimed_at timestamptz NOT NULL
);

-- A slot outlives a revoked job until its browser stops or its lease expires.
-- Otherwise rapid unpublish/publish cycles could exceed either capacity cap.
CREATE TABLE sandbox_app_preview_leases (
    slot smallint PRIMARY KEY CHECK (slot IN (1, 2)),
    tenant_id text NOT NULL UNIQUE,
    lease_id uuid NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL
);

CREATE FUNCTION discard_sandbox_app_previews() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_TABLE_NAME = 'sandbox_apps' THEN
        DELETE FROM sandbox_app_previews WHERE tenant_id = OLD.tenant_id
          AND sandbox_id = OLD.sandbox_id AND incarnation = OLD.incarnation;
    ELSE
        DELETE FROM sandbox_app_previews
          WHERE tenant_id = COALESCE(NULLIF(OLD.instance_id, ''), OLD.tenant_id)
          AND sandbox_id = OLD.id AND incarnation = OLD.workspace_incarnation;
    END IF;
    RETURN NULL;
END;
$$;

-- Cover old gateways, direct lifecycle transitions and soft deletion too.
-- Hard deletes cascade through sandbox_apps and sandbox_app_releases.
CREATE TRIGGER sandbox_app_previews_unpublished
    AFTER UPDATE OF published ON sandbox_apps
    FOR EACH ROW WHEN (OLD.published AND NOT NEW.published)
    EXECUTE FUNCTION discard_sandbox_app_previews();

CREATE TRIGGER sandbox_app_previews_deleted
    AFTER UPDATE OF workspace_incarnation, destroyed_at, desired_state, lifecycle_state, tenant_id, instance_id ON sandbox_instances
    FOR EACH ROW WHEN (OLD.workspace_incarnation IS DISTINCT FROM NEW.workspace_incarnation
        OR COALESCE(NULLIF(OLD.instance_id, ''), OLD.tenant_id) IS DISTINCT FROM COALESCE(NULLIF(NEW.instance_id, ''), NEW.tenant_id)
        OR (OLD.destroyed_at IS NULL AND NEW.destroyed_at IS NOT NULL)
        OR (OLD.desired_state <> 'terminated' AND NEW.desired_state = 'terminated')
        OR (OLD.lifecycle_state <> 'terminated' AND NEW.lifecycle_state = 'terminated'))
    EXECUTE FUNCTION discard_sandbox_app_previews();
