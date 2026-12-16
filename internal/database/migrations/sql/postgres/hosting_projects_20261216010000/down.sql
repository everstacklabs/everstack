SET LOCAL lock_timeout = '5s';

DO $$
BEGIN
    LOCK TABLE hosting_projects, hosting_environments, hosting_components, hosting_placements IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM hosting_projects)
       OR EXISTS (SELECT 1 FROM hosting_environments)
       OR EXISTS (SELECT 1 FROM hosting_components)
       OR EXISTS (SELECT 1 FROM hosting_placements) THEN
        RAISE EXCEPTION 'refusing to drop nonempty hosting project tables';
    END IF;
    DROP INDEX hosting_pending_machines;
    DROP TABLE hosting_placements, hosting_components, hosting_environments, hosting_projects;
END;
$$;
