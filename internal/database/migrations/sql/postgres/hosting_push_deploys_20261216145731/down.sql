SET LOCAL lock_timeout = '5s';

-- Disable admission and drain pending releases before rolling back.
DO $$
BEGIN
    LOCK TABLE hosting_push_sources, hosting_push_rules, hosting_push_runs, hosting_push_events IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM hosting_push_sources)
       OR EXISTS (SELECT 1 FROM hosting_push_rules)
       OR EXISTS (SELECT 1 FROM hosting_push_runs)
       OR EXISTS (SELECT 1 FROM hosting_push_events) THEN
        RAISE EXCEPTION 'refusing to drop nonempty hosting push deployment tables';
    END IF;
    DROP TABLE hosting_push_events, hosting_push_runs, hosting_push_rules, hosting_push_sources;
END;
$$;
