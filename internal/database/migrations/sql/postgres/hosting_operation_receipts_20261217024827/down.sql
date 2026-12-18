SET LOCAL lock_timeout = '5s';

DO $$
BEGIN
    LOCK TABLE hosting_operation_receipts IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM hosting_operation_receipts) THEN
        RAISE EXCEPTION 'refusing to drop nonempty hosting operation receipts';
    END IF;
    LOCK TABLE hosting_push_rules IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM hosting_push_rules WHERE settings_digest_version IS NOT NULL) THEN
        RAISE EXCEPTION 'refusing to drop populated push settings digest versions';
    END IF;
    ALTER TABLE hosting_push_rules DROP COLUMN settings_digest_version;
    DROP TABLE hosting_operation_receipts;
END;
$$;
