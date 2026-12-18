DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM browser_usage_windows WHERE cost_micros_per_hour IS NOT NULL) THEN
        RAISE EXCEPTION 'Cannot drop captured browser rates while priced windows exist.';
    END IF;
END $$;
ALTER TABLE browser_usage_windows
    DROP COLUMN IF EXISTS cost_micros_per_hour,
    DROP COLUMN IF EXISTS increment_seconds,
    DROP COLUMN IF EXISTS minimum_seconds;
COMMENT ON COLUMN browser_usage_windows.cost_micros IS
    'Finalized USD cost multiplied by 1,000,000. Computed from the canonical browser runtime contract.'
