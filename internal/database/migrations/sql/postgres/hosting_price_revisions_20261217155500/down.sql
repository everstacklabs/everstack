SET LOCAL lock_timeout = '5s';

-- A binary rollback can leave the table in place. Losing a visibility
-- decision could make tentative rates visible again on startup.
DO $$
BEGIN
    LOCK TABLE hosting_price_revisions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (
        SELECT 1 FROM hosting_price_revisions
        WHERE version <> 1 OR effective_month <> DATE '2026-12-01'
           OR created_by <> 'embedded seed' OR note IS NOT NULL
           OR sha256 <> decode('108d1aa300e25ce4769ca5a655572b079c9830a4879c3009484507cc348de883', 'hex')
    ) THEN
        RAISE EXCEPTION 'Cannot remove published Hosting price history';
    END IF;
    DROP TABLE hosting_price_revisions;
    DROP FUNCTION guard_hosting_price_revision();
END;
$$;
