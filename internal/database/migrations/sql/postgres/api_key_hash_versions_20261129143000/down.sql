DO $$ BEGIN
    RAISE EXCEPTION 'API key hash upgrades are forward-only; retain the upgrade ledger and use a compatible reader';
END $$;
