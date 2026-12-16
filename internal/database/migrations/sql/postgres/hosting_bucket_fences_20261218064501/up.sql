SET LOCAL lock_timeout = '5s';

-- An empty, separately migrated gateway database must never acknowledge
-- cleanup on behalf of the one that actually owns the files.
CREATE TABLE hosting_bucket_gateway (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    id        uuid NOT NULL DEFAULT gen_random_uuid()
);
INSERT INTO hosting_bucket_gateway DEFAULT VALUES;

-- Enrollment and the first bucket commit together. The permanent fence
-- survives the bucket, tenant deletion, stale caches and binary rollback.
CREATE TABLE hosting_bucket_fences (
    tenant_id   text PRIMARY KEY CHECK (tenant_id <> ''),
    request_id  uuid
);

-- A grant may be closed once. Re-enrollment and a stale worker must
-- never remove or replace the decision, including after tenant teardown.
CREATE FUNCTION protect_hosting_bucket_fence() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.tenant_id = OLD.tenant_id
        AND OLD.request_id IS NULL AND NEW.request_id IS NOT NULL THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'hosting bucket fence is permanent' USING ERRCODE = '23503';
END;
$$;

CREATE TRIGGER protect_hosting_bucket_fence
    BEFORE UPDATE OR DELETE ON hosting_bucket_fences
    FOR EACH ROW EXECUTE FUNCTION protect_hosting_bucket_fence();

-- An older writer may know the bucket schema but lack the control-plane
-- check. Block new buckets, new writers and promotion for closed or
-- unregistered tenants. Cleanup and lease release must still work.
CREATE FUNCTION require_hosting_bucket_admission() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    PERFORM 1 FROM hosting_bucket_fences
        WHERE tenant_id = NEW.tenant_id AND request_id IS NULL FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'hosting bucket admission closed' USING ERRCODE = '23503';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER hosting_bucket_admission
    BEFORE INSERT ON hosting_buckets
    FOR EACH ROW EXECUTE FUNCTION require_hosting_bucket_admission();

CREATE TRIGGER hosting_bucket_writer_admission
    BEFORE INSERT OR UPDATE OF state, lease_id ON hosting_bucket_objects
    FOR EACH ROW WHEN (NEW.state = 'ready' OR (NEW.state = 'uploading' AND NEW.lease_id IS NOT NULL))
    EXECUTE FUNCTION require_hosting_bucket_admission();
