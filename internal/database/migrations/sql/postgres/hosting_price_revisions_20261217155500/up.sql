SET LOCAL lock_timeout = '5s';

-- Regional gateway configuration. There are no tenant terms or charges here.
CREATE TABLE hosting_price_revisions (
    version         bigint PRIMARY KEY CHECK (version > 0),
    effective_month date NOT NULL CHECK (isfinite(effective_month) AND extract(day FROM effective_month) = 1),
    content         bytea NOT NULL CHECK (octet_length(content) BETWEEN 1 AND 1048576),
    sha256          bytea NOT NULL CHECK (octet_length(sha256) = 32 AND sha256 = sha256(content)),
    created_by      text NOT NULL CHECK (length(btrim(created_by)) BETWEEN 1 AND 128),
    note            text CHECK (length(note) <= 1024),
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE FUNCTION guard_hosting_price_revision() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    latest bigint;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'Hosting price revisions are append only';
    END IF;

    -- Use the same transaction lock as the seed and operator writers.
    PERFORM pg_advisory_xact_lock(hashtextextended('hosting_price_revisions', 0));
    SELECT COALESCE(max(version), 0) INTO latest FROM hosting_price_revisions;
    IF NEW.version <> latest + 1 THEN
        RAISE EXCEPTION 'Hosting price version must be the next version';
    END IF;

    -- Fresh installations after December 2026 still need the identical seed.
    -- Only the exact embedded bytes for version one may predate this month.
    IF NEW.effective_month < date_trunc('month', clock_timestamp() AT TIME ZONE 'UTC')::date
       AND NOT (NEW.version = 1 AND NEW.effective_month = DATE '2026-12-01'
           AND NEW.sha256 = decode('108d1aa300e25ce4769ca5a655572b079c9830a4879c3009484507cc348de883', 'hex')) THEN
        RAISE EXCEPTION 'Hosting prices cannot be backdated';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER hosting_price_guard
    BEFORE INSERT OR UPDATE OR DELETE ON hosting_price_revisions
    FOR EACH ROW EXECUTE FUNCTION guard_hosting_price_revision();
CREATE TRIGGER hosting_price_no_truncate
    BEFORE TRUNCATE ON hosting_price_revisions
    FOR EACH STATEMENT EXECUTE FUNCTION guard_hosting_price_revision();
