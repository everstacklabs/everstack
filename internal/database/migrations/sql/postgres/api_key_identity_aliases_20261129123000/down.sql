-- Aliases become necessary after the first stable-identity write. Refuse to
-- remove compatibility data; use a forward fix or a coordinated data restore.
DO $$ BEGIN
    RAISE EXCEPTION 'API key identity migration is forward-only; aliases must survive hash rotation';
END $$;
