SET LOCAL lock_timeout = '5s';

-- Placement history for scoped reads. Rows are written by the row triggers
-- below and repaired by internal/hosting/scopes. There are no foreign keys:
-- removing a project, environment or machine never erases history.
-- restricted only ever goes from false to true.
CREATE TABLE hosting_placement_intervals (
    tenant_id        text NOT NULL,
    interval_id      uuid NOT NULL DEFAULT gen_random_uuid(),
    placement_id     uuid NOT NULL,
    project_id       text NOT NULL,
    environment_id   text NOT NULL,
    component_id     text NOT NULL,
    kind             text NOT NULL CHECK (kind IN ('app','worker','sandbox','postgres','redis','function','agent','site','bucket')),
    resource_id      text NOT NULL,
    sandbox_id       text,
    incarnation      text,
    machine_tenant   text,
    restricted       boolean NOT NULL,
    valid_from       timestamptz NOT NULL,
    verified_through timestamptz NOT NULL,
    valid_until      timestamptz,
    uncertain        boolean NOT NULL DEFAULT false,
    PRIMARY KEY (tenant_id, interval_id),
    CHECK (verified_through >= valid_from),
    CHECK (valid_until IS NULL OR (valid_until >= valid_from AND verified_through = valid_until))
);
CREATE UNIQUE INDEX hosting_intervals_open ON hosting_placement_intervals (tenant_id, placement_id) WHERE valid_until IS NULL;
CREATE INDEX hosting_intervals_by_resource ON hosting_placement_intervals (tenant_id, kind, resource_id, valid_from);
CREATE INDEX hosting_intervals_by_env ON hosting_placement_intervals (tenant_id, project_id, environment_id, valid_from);
CREATE INDEX hosting_intervals_by_machine ON hosting_placement_intervals (sandbox_id, incarnation) WHERE sandbox_id IS NOT NULL;

-- Promotion deletes every target of an app and inserts the new set in one
-- transaction, so the same machine and release can close and reopen.
CREATE TABLE hosting_app_target_intervals (
    tenant_id          text NOT NULL,
    interval_id        uuid NOT NULL DEFAULT gen_random_uuid(),
    origin_sandbox_id  text NOT NULL,
    origin_incarnation text NOT NULL,
    release_id         text NOT NULL,
    position           int NOT NULL,
    sandbox_id         text NOT NULL,
    incarnation        text NOT NULL,
    machine_tenant     text NOT NULL,
    restricted         boolean NOT NULL,
    valid_from         timestamptz NOT NULL,
    verified_through   timestamptz NOT NULL,
    valid_until        timestamptz,
    uncertain          boolean NOT NULL DEFAULT false,
    PRIMARY KEY (tenant_id, interval_id),
    CHECK (verified_through >= valid_from),
    CHECK (valid_until IS NULL OR (valid_until >= valid_from AND verified_through = valid_until))
);
CREATE UNIQUE INDEX hosting_targets_open ON hosting_app_target_intervals (sandbox_id) WHERE valid_until IS NULL;
CREATE INDEX hosting_targets_by_origin ON hosting_app_target_intervals (tenant_id, origin_sandbox_id, valid_from);
-- The marker trigger runs inside a deploy and needs this lookup.
CREATE INDEX hosting_targets_by_machine ON hosting_app_target_intervals (sandbox_id, incarnation);

-- Unknown counts as private. A failed lookup never opens a public interval.
CREATE FUNCTION hosting_interval_restricted(p_sandbox text, p_incarnation text) RETURNS boolean
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF p_sandbox IS NULL OR p_incarnation IS NULL THEN
        RETURN true;
    END IF;
    RETURN EXISTS (SELECT 1 FROM sandbox_app_private_machines
        WHERE sandbox_id = p_sandbox AND incarnation = p_incarnation);
EXCEPTION WHEN OTHERS THEN
    RETURN true;
END;
$$;

-- The lock class 1213416272 is shared with internal/hosting/scopes. A
-- machine open and a private marker both take it, so neither misses the
-- other. Closes read only OLD columns and join nothing: during a cascade
-- the parent rows may already be gone. Errors never fail the write; the
-- reader then clips the interval at verified_through.
CREATE FUNCTION hosting_intervals_on_placement() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    ts_now timestamptz := statement_timestamp();
BEGIN
    IF TG_OP IN ('DELETE', 'UPDATE') THEN
        BEGIN
            UPDATE hosting_placement_intervals
               SET valid_until = GREATEST(valid_from, ts_now), verified_through = GREATEST(valid_from, ts_now)
             WHERE tenant_id = OLD.tenant_id AND placement_id = OLD.placement_id AND valid_until IS NULL;
        EXCEPTION WHEN OTHERS THEN
            RAISE WARNING 'hosting placement interval close failed: % %', SQLSTATE, SQLERRM;
        END;
    END IF;
    IF TG_OP IN ('INSERT', 'UPDATE') THEN
        BEGIN
            IF NEW.sandbox_id IS NOT NULL THEN
                PERFORM pg_advisory_xact_lock(1213416272, hashtext(NEW.sandbox_id));
            END IF;
            UPDATE hosting_placement_intervals SET valid_until = verified_through, uncertain = true
             WHERE tenant_id = NEW.tenant_id AND placement_id = NEW.placement_id AND valid_until IS NULL;
            INSERT INTO hosting_placement_intervals (tenant_id, placement_id, project_id, environment_id,
                component_id, kind, resource_id, sandbox_id, incarnation, machine_tenant, restricted,
                valid_from, verified_through)
            VALUES (NEW.tenant_id, NEW.placement_id, NEW.project_id, NEW.environment_id,
                NEW.component_id, NEW.kind, COALESCE(NEW.sandbox_id, NEW.service_id), NEW.sandbox_id,
                NEW.incarnation, (SELECT s.tenant_id FROM sandbox_instances s WHERE s.id = NEW.sandbox_id),
                NEW.sandbox_id IS NOT NULL AND hosting_interval_restricted(NEW.sandbox_id, NEW.incarnation),
                ts_now, ts_now);
        EXCEPTION WHEN OTHERS THEN
            RAISE WARNING 'hosting placement interval open failed: % %', SQLSTATE, SQLERRM;
        END;
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION hosting_intervals_on_product() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    ts_now timestamptz := statement_timestamp();
BEGIN
    IF TG_OP IN ('DELETE', 'UPDATE') THEN
        BEGIN
            UPDATE hosting_placement_intervals
               SET valid_until = GREATEST(valid_from, ts_now), verified_through = GREATEST(valid_from, ts_now)
             WHERE tenant_id = OLD.tenant_id AND placement_id = OLD.placement_id AND valid_until IS NULL;
        EXCEPTION WHEN OTHERS THEN
            RAISE WARNING 'hosting product interval close failed: % %', SQLSTATE, SQLERRM;
        END;
    END IF;
    IF TG_OP IN ('INSERT', 'UPDATE') THEN
        BEGIN
            UPDATE hosting_placement_intervals SET valid_until = verified_through, uncertain = true
             WHERE tenant_id = NEW.tenant_id AND placement_id = NEW.placement_id AND valid_until IS NULL;
            INSERT INTO hosting_placement_intervals (tenant_id, placement_id, project_id, environment_id,
                component_id, kind, resource_id, restricted, valid_from, verified_through)
            VALUES (NEW.tenant_id, NEW.placement_id, NEW.project_id, NEW.environment_id,
                NEW.component_id, NEW.kind, NEW.resource_id::text, false, ts_now, ts_now);
        EXCEPTION WHEN OTHERS THEN
            RAISE WARNING 'hosting product interval open failed: % %', SQLSTATE, SQLERRM;
        END;
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION hosting_intervals_on_target() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    ts_now timestamptz := statement_timestamp();
    app_tenant text;
    origin text;
    origin_inc text;
BEGIN
    IF TG_OP = 'DELETE' THEN
        BEGIN
            UPDATE hosting_app_target_intervals
               SET valid_until = GREATEST(valid_from, ts_now), verified_through = GREATEST(valid_from, ts_now)
             WHERE sandbox_id = OLD.sandbox_id AND valid_until IS NULL;
        EXCEPTION WHEN OTHERS THEN
            RAISE WARNING 'hosting target interval close failed: % %', SQLSTATE, SQLERRM;
        END;
        RETURN NULL;
    END IF;
    BEGIN
        PERFORM pg_advisory_xact_lock(1213416272, hashtext(NEW.sandbox_id));
        SELECT a.tenant_id, a.sandbox_id, a.incarnation INTO app_tenant, origin, origin_inc
          FROM sandbox_app_releases r JOIN sandbox_apps a ON a.label = r.app_label
         WHERE r.id = NEW.release_id;
        IF NOT FOUND THEN
            RAISE WARNING 'hosting target interval open skipped: release has no app';
            RETURN NULL;
        END IF;
        UPDATE hosting_app_target_intervals SET valid_until = verified_through, uncertain = true
         WHERE sandbox_id = NEW.sandbox_id AND valid_until IS NULL;
        INSERT INTO hosting_app_target_intervals (tenant_id, origin_sandbox_id, origin_incarnation,
            release_id, position, sandbox_id, incarnation, machine_tenant, restricted,
            valid_from, verified_through)
        VALUES (app_tenant, origin, origin_inc, NEW.release_id, NEW.position, NEW.sandbox_id,
            NEW.incarnation, COALESCE((SELECT s.tenant_id FROM sandbox_instances s WHERE s.id = NEW.sandbox_id), ''),
            hosting_interval_restricted(NEW.sandbox_id, NEW.incarnation), ts_now, ts_now);
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'hosting target interval open failed: % %', SQLSTATE, SQLERRM;
    END;
    RETURN NULL;
END;
$$;

CREATE FUNCTION hosting_intervals_on_machine() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    ts_now timestamptz := statement_timestamp();
BEGIN
    BEGIN
        UPDATE hosting_placement_intervals
           SET valid_until = GREATEST(valid_from, ts_now), verified_through = GREATEST(valid_from, ts_now)
         WHERE sandbox_id = OLD.id AND valid_until IS NULL;
        UPDATE hosting_app_target_intervals
           SET valid_until = GREATEST(valid_from, ts_now), verified_through = GREATEST(valid_from, ts_now)
         WHERE sandbox_id = OLD.id AND valid_until IS NULL;
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'hosting machine interval close failed: % %', SQLSTATE, SQLERRM;
    END;
    RETURN NULL;
END;
$$;

-- No exception block: a swallowed failure here would be a leak, so a
-- broken history fails the variables save instead.
CREATE FUNCTION hosting_intervals_on_marker() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(1213416272, hashtext(NEW.sandbox_id));
    UPDATE hosting_placement_intervals SET restricted = true
     WHERE sandbox_id = NEW.sandbox_id AND incarnation = NEW.incarnation AND NOT restricted;
    UPDATE hosting_app_target_intervals SET restricted = true
     WHERE sandbox_id = NEW.sandbox_id AND incarnation = NEW.incarnation AND NOT restricted;
    RETURN NULL;
END;
$$;

CREATE TRIGGER hosting_intervals_placement
    AFTER INSERT OR DELETE OR UPDATE OF environment_id, component_id, sandbox_id, incarnation, service_id, placement_id
    ON hosting_placements
    FOR EACH ROW EXECUTE FUNCTION hosting_intervals_on_placement();

CREATE TRIGGER hosting_intervals_product
    AFTER INSERT OR DELETE OR UPDATE OF environment_id, component_id, kind, resource_id, placement_id
    ON hosting_product_placements
    FOR EACH ROW EXECUTE FUNCTION hosting_intervals_on_product();

CREATE TRIGGER hosting_intervals_target
    AFTER INSERT OR DELETE ON sandbox_app_targets
    FOR EACH ROW EXECUTE FUNCTION hosting_intervals_on_target();

-- The condition is copied from sandbox_app_previews_deleted.
CREATE TRIGGER hosting_intervals_machine
    AFTER UPDATE OF workspace_incarnation, destroyed_at, desired_state, lifecycle_state, tenant_id, instance_id ON sandbox_instances
    FOR EACH ROW WHEN (OLD.workspace_incarnation IS DISTINCT FROM NEW.workspace_incarnation
        OR COALESCE(NULLIF(OLD.instance_id, ''), OLD.tenant_id) IS DISTINCT FROM COALESCE(NULLIF(NEW.instance_id, ''), NEW.tenant_id)
        OR (OLD.destroyed_at IS NULL AND NEW.destroyed_at IS NOT NULL)
        OR (OLD.desired_state <> 'terminated' AND NEW.desired_state = 'terminated')
        OR (OLD.lifecycle_state <> 'terminated' AND NEW.lifecycle_state = 'terminated'))
    EXECUTE FUNCTION hosting_intervals_on_machine();

CREATE TRIGGER hosting_intervals_marker
    AFTER INSERT ON sandbox_app_private_machines
    FOR EACH ROW EXECUTE FUNCTION hosting_intervals_on_marker();

-- Backfill only rows that are live now, from now. Never from placed_at:
-- that would bridge time nobody observed. The predicate is a copy of
-- livePlacements and liveTargets in internal/hosting/scopes/liveness.go,
-- keyed on each row's own tenant. Existing markers never fire the marker
-- trigger again (they are inserted ON CONFLICT DO NOTHING), so restricted
-- is read from them here.
INSERT INTO hosting_placement_intervals (tenant_id, placement_id, project_id, environment_id, component_id,
    kind, resource_id, sandbox_id, incarnation, machine_tenant, restricted, valid_from, verified_through)
SELECT live.tenant_id, live.placement_id, live.project_id, live.environment_id, live.component_id,
    live.kind, live.resource_id, live.sandbox_id, live.incarnation, live.machine_tenant,
    live.sandbox_id IS NOT NULL AND (live.incarnation IS NULL OR EXISTS (SELECT 1 FROM sandbox_app_private_machines m
        WHERE m.sandbox_id = live.sandbox_id AND m.incarnation = live.incarnation)),
    now(), now()
FROM (
 SELECT h.tenant_id, h.placement_id, h.project_id, h.environment_id, h.component_id, h.kind,
   COALESCE(h.sandbox_id, h.service_id)::text AS resource_id, h.sandbox_id::text AS sandbox_id, h.incarnation,
   s.tenant_id::text AS machine_tenant
 FROM hosting_placements h
 LEFT JOIN sandbox_instances s ON s.id = h.sandbox_id
 WHERE h.sandbox_id IS NULL OR (s.workspace_incarnation = h.incarnation
   AND COALESCE(NULLIF(s.instance_id, ''), s.tenant_id) = h.tenant_id
   AND s.destroyed_at IS NULL AND s.tenant_id <> ''
   AND s.desired_state IS DISTINCT FROM 'terminated' AND s.lifecycle_state IS DISTINCT FROM 'terminated')
 UNION ALL
 SELECT p.tenant_id, p.placement_id, p.project_id, p.environment_id, p.component_id, p.kind,
   p.resource_id::text, NULL, NULL, NULL
 FROM hosting_product_placements p
) live;

INSERT INTO hosting_app_target_intervals (tenant_id, origin_sandbox_id, origin_incarnation, release_id,
    position, sandbox_id, incarnation, machine_tenant, restricted, valid_from, verified_through)
SELECT live.tenant_id, live.origin_sandbox_id, live.origin_incarnation, live.release_id,
    live.position, live.sandbox_id, live.incarnation, live.machine_tenant,
    EXISTS (SELECT 1 FROM sandbox_app_private_machines m
        WHERE m.sandbox_id = live.sandbox_id AND m.incarnation = live.incarnation),
    now(), now()
FROM (
 SELECT a.tenant_id::text AS tenant_id, a.sandbox_id::text AS origin_sandbox_id, a.incarnation AS origin_incarnation,
   t.release_id, t.position, t.sandbox_id, t.incarnation, s.tenant_id::text AS machine_tenant
 FROM sandbox_app_targets t
 JOIN sandbox_app_releases r ON r.id = t.release_id AND r.state = 'live'
 JOIN sandbox_apps a ON a.label = r.app_label AND a.active_release = r.id
 JOIN sandbox_instances s ON s.id = t.sandbox_id AND s.workspace_incarnation = t.incarnation
   AND COALESCE(NULLIF(s.instance_id, ''), s.tenant_id) = a.tenant_id
   AND s.destroyed_at IS NULL AND s.tenant_id <> ''
   AND s.desired_state IS DISTINCT FROM 'terminated' AND s.lifecycle_state IS DISTINCT FROM 'terminated'
) live;
