SET LOCAL lock_timeout = '5s';

-- History cannot be re-derived, so refuse to drop it once anything is recorded.
DO $$
BEGIN
    LOCK TABLE hosting_placement_intervals, hosting_app_target_intervals IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM hosting_placement_intervals)
       OR EXISTS (SELECT 1 FROM hosting_app_target_intervals) THEN
        RAISE EXCEPTION 'refusing to drop nonempty hosting interval tables'
            USING HINT = 'Placement history cannot be re-derived. To discard it and downgrade, run: '
                || 'TRUNCATE hosting_placement_intervals; TRUNCATE hosting_app_target_intervals;';
    END IF;
    DROP TRIGGER hosting_intervals_marker ON sandbox_app_private_machines;
    DROP TRIGGER hosting_intervals_machine_delete ON sandbox_instances;
    DROP TRIGGER hosting_intervals_machine ON sandbox_instances;
    DROP TRIGGER hosting_intervals_target ON sandbox_app_targets;
    DROP TRIGGER hosting_intervals_product ON hosting_product_placements;
    DROP TRIGGER hosting_intervals_placement ON hosting_placements;
    DROP FUNCTION hosting_intervals_on_marker(), hosting_intervals_on_machine(), hosting_intervals_on_target(),
        hosting_intervals_on_product(), hosting_intervals_on_placement(), hosting_interval_machine_live(text, text, text),
        hosting_interval_restricted(text, text);
    DROP TABLE hosting_app_target_intervals, hosting_placement_intervals;
END;
$$;
