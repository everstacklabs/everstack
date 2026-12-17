SELECT p.id AS project_id, p.slug AS project_slug, p.name AS project_name, p.revision,
       e.id AS production_id, e.name AS environment_name,
       COALESCE(c.id,'') AS id, COALESCE(c.slug,'') AS slug, COALESCE(c.name,'') AS name,
       COALESCE(c.kind,'') AS kind,
       COALESCE(c.resource_id::text,'') AS bucket_id, COALESCE(c.placement_id::text,'') AS placement_id,
       CASE WHEN c.resource_id IS NOT NULL OR s.id IS NOT NULL OR d.id IS NOT NULL THEN 'placed'
            WHEN h.sandbox_id IS NOT NULL AND EXISTS (
                SELECT 1 FROM sandbox_instances old WHERE old.id=h.sandbox_id
                AND COALESCE(NULLIF(old.instance_id,''),old.tenant_id)=$1
                AND old.workspace_incarnation<>h.incarnation) THEN 'machine_replaced'
            ELSE 'missing' END AS placement,
       COALESCE(s.id,'') AS sandbox_id, COALESCE(d.id,'') AS service_id,
       COALESCE(d.status,'') AS database_status, COALESCE(a.label,'') AS label,
       COALESCE(live.id,'') AS serving_release, COALESCE(pending.id,'') AS pending_release,
       COALESCE(failure.id,'') AS last_failure, failure.finished_at AS failed_at,
       CASE WHEN a.verified_until>now() THEN COALESCE(a.custom_domain,'') ELSE '' END AS verified_domain,
       health.targets, health.ready,
       CASE WHEN live.id=a.port_release AND live.live_at IS NOT NULL THEN true
            WHEN health.ready>0 THEN true
            WHEN health.failed IS NOT NULL AND (health.checked IS NULL OR health.failed>=health.checked) THEN false
            WHEN health.checked IS NOT NULL THEN true END AS healthy,
       CASE WHEN live.id=a.port_release THEN live.live_at
            WHEN health.ready>0 THEN health.checked ELSE greatest(health.failed,health.checked) END AS checked_at,
       COALESCE(links.service_id,'') AS linked_service, COALESCE(links.state,'') AS link_state,
       links.service_id IS NOT NULL AND db_placement.service_id IS NULL AS outside
FROM hosting_projects p
JOIN hosting_environments e ON e.tenant_id=p.tenant_id AND e.project_id=p.id AND e.kind='production'
LEFT JOIN LATERAL (
    SELECT * FROM ({{definitions}}) slots
    WHERE tenant_id=p.tenant_id AND project_id=p.id AND (environment_id IS NULL OR environment_id=e.id)
    ORDER BY slug,id LIMIT $4
) c ON true
LEFT JOIN hosting_placements h ON h.tenant_id=p.tenant_id AND h.project_id=p.id
    AND h.environment_id=e.id AND h.component_id=c.id AND h.kind=c.kind
LEFT JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation
    AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
    AND s.destroyed_at IS NULL AND s.desired_state<>'terminated'
    AND s.lifecycle_state NOT IN ('terminated','terminating')
LEFT JOIN sandbox_app_services d ON d.tenant_id=$1 AND d.id=h.service_id AND d.kind=c.kind
-- Publication determines which release serves, never whether the app exists.
LEFT JOIN sandbox_apps a ON a.tenant_id=$1 AND a.sandbox_id=s.id AND a.incarnation=s.workspace_incarnation
LEFT JOIN sandbox_app_releases live ON live.app_label=a.label AND live.id=COALESCE(a.active_release,a.port_release)
    AND live.state='live' AND a.published AND s.desired_state='running'
    AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')
    AND (a.active_release IS NOT NULL OR (a.run_id=s.workspace_run_id AND s.lifecycle_state='running'))
LEFT JOIN sandbox_app_releases pending ON pending.app_label=a.label AND pending.id=a.pending_release
    AND pending.state IN ('queued','building')
LEFT JOIN LATERAL (
    SELECT id, finished_at FROM sandbox_app_releases
    WHERE app_label=a.label AND state='failed' ORDER BY created_at DESC,id DESC LIMIT 1
) failure ON true
-- A successful target gets a 60s lease. Failed probes clear it but leave
-- next_probe set to 10s after the check began. Other states have no sample.
LEFT JOIN LATERAL (
    SELECT count(*) AS targets,
           count(*) FILTER (WHERE t.wanted AND t.ready_until>now() AND t.run_id=m.workspace_run_id
                AND m.lifecycle_state='running' AND m.desired_state='running'
                AND COALESCE(m.config->>'network_mode','') IN ('','allow','whitelist')
                AND (t.position=0 OR (m.agent_id IS NULL AND NOT m.persistent))) AS ready,
           max(t.ready_until) FILTER (WHERE t.wanted AND t.run_id=m.workspace_run_id) - interval '60 seconds' AS checked,
           max(t.next_probe) FILTER (WHERE t.wanted AND t.run_id=m.workspace_run_id
                AND t.detail='Health check failed' AND t.ready_until IS NULL) - interval '10 seconds' AS failed
    FROM sandbox_app_targets t JOIN sandbox_instances m ON m.id=t.sandbox_id
        AND m.workspace_incarnation=t.incarnation AND COALESCE(NULLIF(m.instance_id,''),m.tenant_id)=$1 AND m.destroyed_at IS NULL
    WHERE t.release_id=live.id
) health ON true
LEFT JOIN LATERAL (
    SELECT l.service_id,
        CASE WHEN bool_or(v.is_current) AND bool_or(v.version=live.spec->>'variable_version') THEN 'both'
             WHEN bool_or(v.is_current) THEN 'saved' ELSE 'serving' END AS state
    FROM sandbox_app_environments v
    JOIN sandbox_app_environment_services l ON l.tenant_id=v.tenant_id AND l.app_label=v.app_label AND l.version=v.version
    WHERE v.tenant_id=$1 AND v.app_label=a.label AND (v.is_current OR v.version=live.spec->>'variable_version')
    GROUP BY l.service_id ORDER BY l.service_id LIMIT 4
) links ON true
LEFT JOIN hosting_placements db_placement ON db_placement.tenant_id=$1 AND db_placement.project_id=p.id
    AND db_placement.environment_id=e.id AND db_placement.service_id=links.service_id
WHERE p.tenant_id=$1 AND p.slug=$2 AND e.slug=$3
ORDER BY c.slug,c.id,links.service_id
