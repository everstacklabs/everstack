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
-- The retention sweep's lookup.
CREATE INDEX hosting_intervals_expiry ON hosting_placement_intervals (valid_until) WHERE valid_until IS NOT NULL;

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
CREATE INDEX hosting_targets_expiry ON hosting_app_target_intervals (valid_until) WHERE valid_until IS NOT NULL;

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

-- True only when the machine row exists now and is live for this tenant
-- and incarnation. The predicate is a copy of liveMachine in
-- internal/hosting/scopes/liveness.go. A failed lookup is not live.
CREATE FUNCTION hosting_interval_machine_live(p_sandbox text, p_incarnation text, p_tenant text) RETURNS boolean
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    RETURN EXISTS (SELECT 1 FROM sandbox_instances s
        WHERE s.id = p_sandbox AND s.workspace_incarnation = p_incarnation
          AND COALESCE(NULLIF(s.instance_id, ''), s.tenant_id) = p_tenant
          AND s.destroyed_at IS NULL AND s.tenant_id <> ''
          AND s.desired_state IS DISTINCT FROM 'terminated' AND s.lifecycle_state IS DISTINCT FROM 'terminated');
EXCEPTION WHEN OTHERS THEN
    RETURN false;
END;
$$;

-- The lock class 1213416272 is shared with internal/hosting/scopes. A
-- machine open and a private marker both take it, so neither misses the
-- other. Errors never fail the write; the reader then clips the interval
-- at verified_through.
--
-- A close extends an interval to now only when the interval was live just
-- before the event. Otherwise an earlier close was missed, and nobody
-- observed the time since verified_through: the interval closes there,
-- uncertain, so it can never cover another owner's or another
-- incarnation's time as certain history.
--
-- lock_timeout bounds every wait in these functions (the machine lock, row
-- locks on intervals) at 500ms, below deadlock_timeout and every statement
-- timeout in the gateway, so a wait loses history instead of failing the
-- customer's write. The marker trigger is the exception, by design.
CREATE FUNCTION hosting_intervals_on_placement() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT SET lock_timeout = '500ms' AS $$
DECLARE
    ts_now timestamptz := statement_timestamp();
BEGIN
    IF TG_OP IN ('DELETE', 'UPDATE') THEN
        BEGIN
            -- The machine row is unchanged by this event, so its state now is
            -- its state just before. A machine delete closed everything
            -- before this cascade ran (hosting_intervals_machine_delete).
            UPDATE hosting_placement_intervals
               SET valid_until = CASE WHEN sandbox_id IS NULL OR hosting_interval_machine_live(sandbox_id, incarnation, tenant_id)
                       THEN GREATEST(valid_from, ts_now) ELSE verified_through END,
                   verified_through = CASE WHEN sandbox_id IS NULL OR hosting_interval_machine_live(sandbox_id, incarnation, tenant_id)
                       THEN GREATEST(valid_from, ts_now) ELSE verified_through END,
                   uncertain = uncertain OR NOT (sandbox_id IS NULL OR hosting_interval_machine_live(sandbox_id, incarnation, tenant_id))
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
            -- An open on a machine that is not live is recorded, uncertain,
            -- and the reader shows it as empty.
            INSERT INTO hosting_placement_intervals (tenant_id, placement_id, project_id, environment_id,
                component_id, kind, resource_id, sandbox_id, incarnation, machine_tenant, restricted,
                valid_from, verified_through, uncertain)
            VALUES (NEW.tenant_id, NEW.placement_id, NEW.project_id, NEW.environment_id,
                NEW.component_id, NEW.kind, COALESCE(NEW.sandbox_id, NEW.service_id), NEW.sandbox_id,
                NEW.incarnation, (SELECT s.tenant_id FROM sandbox_instances s WHERE s.id = NEW.sandbox_id),
                NEW.sandbox_id IS NOT NULL AND hosting_interval_restricted(NEW.sandbox_id, NEW.incarnation),
                ts_now, ts_now,
                NEW.sandbox_id IS NOT NULL AND NOT hosting_interval_machine_live(NEW.sandbox_id, NEW.incarnation, NEW.tenant_id));
        EXCEPTION WHEN OTHERS THEN
            RAISE WARNING 'hosting placement interval open failed: % %', SQLSTATE, SQLERRM;
        END;
    END IF;
    RETURN NULL;
END;
$$;

-- A product interval has no machine: it is live exactly while its row exists,
-- so a close at now is always observed.
CREATE FUNCTION hosting_intervals_on_product() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT SET lock_timeout = '500ms' AS $$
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
LANGUAGE plpgsql SET search_path FROM CURRENT SET lock_timeout = '500ms' AS $$
DECLARE
    ts_now timestamptz := statement_timestamp();
    app_tenant text;
    origin text;
    origin_inc text;
BEGIN
    IF TG_OP = 'DELETE' THEN
        BEGIN
            -- A target is live only while its machine is live for the app's
            -- tenant at the target's incarnation.
            UPDATE hosting_app_target_intervals
               SET valid_until = CASE WHEN hosting_interval_machine_live(sandbox_id, incarnation, tenant_id)
                       THEN GREATEST(valid_from, ts_now) ELSE verified_through END,
                   verified_through = CASE WHEN hosting_interval_machine_live(sandbox_id, incarnation, tenant_id)
                       THEN GREATEST(valid_from, ts_now) ELSE verified_through END,
                   uncertain = uncertain OR NOT hosting_interval_machine_live(sandbox_id, incarnation, tenant_id)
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
            valid_from, verified_through, uncertain)
        VALUES (app_tenant, origin, origin_inc, NEW.release_id, NEW.position, NEW.sandbox_id,
            NEW.incarnation, COALESCE((SELECT s.tenant_id FROM sandbox_instances s WHERE s.id = NEW.sandbox_id), ''),
            hosting_interval_restricted(NEW.sandbox_id, NEW.incarnation), ts_now, ts_now,
            NOT hosting_interval_machine_live(NEW.sandbox_id, NEW.incarnation, app_tenant));
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'hosting target interval open failed: % %', SQLSTATE, SQLERRM;
    END;
    RETURN NULL;
END;
$$;

-- Decides from OLD, the machine as it was just before the event: an
-- interval closes at now only if OLD was live for its tenant and
-- incarnation and its placement or target row still exists. Runs AFTER an owner, incarnation or termination change and
-- BEFORE a hard delete, so the delete's cascades find nothing open.
CREATE FUNCTION hosting_intervals_on_machine() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT SET lock_timeout = '500ms' AS $$
DECLARE
    ts_now timestamptz := statement_timestamp();
    was_live boolean := OLD.destroyed_at IS NULL AND OLD.tenant_id <> ''
        AND OLD.desired_state IS DISTINCT FROM 'terminated' AND OLD.lifecycle_state IS DISTINCT FROM 'terminated';
    owner text := COALESCE(NULLIF(OLD.instance_id, ''), OLD.tenant_id);
BEGIN
    BEGIN
        -- Certain only when OLD was live for the interval and its placement
        -- or target row still exists: an interval whose row was already
        -- removed lost its close, and the time since then was not observed.
        UPDATE hosting_placement_intervals i
           SET valid_until = GREATEST(i.valid_from, ts_now), verified_through = GREATEST(i.valid_from, ts_now)
         WHERE i.sandbox_id = OLD.id AND i.valid_until IS NULL
           AND was_live AND i.incarnation = OLD.workspace_incarnation AND i.tenant_id = owner
           AND EXISTS (SELECT 1 FROM hosting_placements h WHERE h.tenant_id = i.tenant_id
               AND h.placement_id = i.placement_id AND h.sandbox_id = i.sandbox_id AND h.incarnation = i.incarnation);
        UPDATE hosting_placement_intervals
           SET valid_until = verified_through, uncertain = true
         WHERE sandbox_id = OLD.id AND valid_until IS NULL;
        UPDATE hosting_app_target_intervals i
           SET valid_until = GREATEST(i.valid_from, ts_now), verified_through = GREATEST(i.valid_from, ts_now)
         WHERE i.sandbox_id = OLD.id AND i.valid_until IS NULL
           AND was_live AND i.incarnation = OLD.workspace_incarnation AND i.tenant_id = owner
           AND EXISTS (SELECT 1 FROM sandbox_app_targets t WHERE t.sandbox_id = i.sandbox_id
               AND t.release_id = i.release_id AND t.incarnation = i.incarnation);
        UPDATE hosting_app_target_intervals
           SET valid_until = verified_through, uncertain = true
         WHERE sandbox_id = OLD.id AND valid_until IS NULL;
    EXCEPTION WHEN OTHERS THEN
        RAISE WARNING 'hosting machine interval close failed: % %', SQLSTATE, SQLERRM;
    END;
    RETURN OLD;
END;
$$;

-- No exception block: a swallowed failure here would be a leak, so a
-- broken history fails the variables save instead. It inherits the
-- caller's lock_timeout. Its machine lock cannot cycle with a promotion's
-- target close and open only because both paths first lock the same
-- sandbox_apps row (releases.go) and a machine targeted by another app is
-- excluded there; loosening that ordering would make a deploy the deadlock
-- victim here.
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

-- BEFORE, so it runs ahead of the foreign key cascades of a hard delete.
CREATE TRIGGER hosting_intervals_machine_delete
    BEFORE DELETE ON sandbox_instances
    FOR EACH ROW EXECUTE FUNCTION hosting_intervals_on_machine();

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
