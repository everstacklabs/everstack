SET LOCAL lock_timeout = '5s';

-- A binary rollback leaves the additive schema in place. Drain all resources
-- and replay fences before an explicit downgrade. Never reset shared usage.
DO $$
BEGIN
    LOCK TABLE hosting_product_placements, hosting_buckets, hosting_bucket_creates,
        hosting_bucket_objects, hosting_bucket_usage IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM hosting_product_placements)
       OR EXISTS (SELECT 1 FROM hosting_buckets)
       OR EXISTS (SELECT 1 FROM hosting_bucket_creates)
       OR EXISTS (SELECT 1 FROM hosting_bucket_objects)
       OR EXISTS (SELECT 1 FROM hosting_bucket_usage WHERE bytes <> 0 OR objects <> 0
                    OR reserved_bytes <> 0 OR reserved_objects <> 0) THEN
        RAISE EXCEPTION 'refusing to drop hosting bucket data or product placements';
    END IF;
    DROP TABLE hosting_bucket_objects, hosting_bucket_creates, hosting_buckets,
        hosting_product_placements, hosting_bucket_usage;
END;
$$;
