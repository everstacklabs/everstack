SET LOCAL lock_timeout = '5s';

DO $$
BEGIN
    LOCK TABLE hosting_bucket_fences, hosting_buckets IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM hosting_bucket_fences) OR EXISTS (SELECT 1 FROM hosting_buckets) THEN
        RAISE EXCEPTION 'refusing to discard hosting bucket protection';
    END IF;
    DROP TRIGGER hosting_bucket_writer_admission ON hosting_bucket_objects;
    DROP TRIGGER hosting_bucket_admission ON hosting_buckets;
    DROP FUNCTION require_hosting_bucket_admission();
    DROP TABLE hosting_bucket_fences, hosting_bucket_gateway;
    DROP FUNCTION protect_hosting_bucket_fence();
END;
$$;
