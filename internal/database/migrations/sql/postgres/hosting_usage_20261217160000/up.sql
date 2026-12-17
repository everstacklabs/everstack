SET LOCAL lock_timeout = '5s';

-- A placement and a paid allocation are independent intervals. Neither
-- history may cascade away when the project or the machine is removed.
CREATE TABLE hosting_usage_bindings (
    tenant_id text NOT NULL CHECK (tenant_id <> ''),
    binding_id uuid NOT NULL DEFAULT gen_random_uuid(),
    project_id text NOT NULL CHECK (project_id <> ''),
    environment_id text NOT NULL CHECK (environment_id <> ''),
    component_id text NOT NULL CHECK (component_id <> ''),
    placement_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('sandbox','app','worker')),
    role text NOT NULL CHECK (role IN ('origin','replica')),
    origin_id text NOT NULL CHECK (origin_id <> ''),
    origin_incarnation text NOT NULL CHECK (origin_incarnation <> ''),
    sandbox_id text NOT NULL CHECK (sandbox_id <> ''),
    incarnation text NOT NULL CHECK (incarnation <> ''),
    meter_tenant_id text NOT NULL CHECK (meter_tenant_id <> ''),
    valid_from timestamptz NOT NULL,
    valid_until timestamptz,
    verified_through timestamptz NOT NULL,
    uncertain boolean NOT NULL DEFAULT false,
    recorded_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, binding_id),
    CHECK ((role = 'origin') = (sandbox_id = origin_id)),
    CHECK (verified_through >= valid_from),
    CHECK (valid_until IS NULL OR (valid_until > valid_from AND verified_through = valid_until))
);
CREATE UNIQUE INDEX hosting_usage_open_machine ON hosting_usage_bindings(tenant_id, sandbox_id)
    WHERE valid_until IS NULL;
CREATE INDEX hosting_usage_machine_history ON hosting_usage_bindings(tenant_id, sandbox_id, incarnation, valid_from);
CREATE INDEX hosting_usage_placement_history ON hosting_usage_bindings(tenant_id, placement_id, valid_from);
CREATE INDEX hosting_usage_project_bindings ON hosting_usage_bindings(tenant_id, project_id, environment_id, component_id);
CREATE INDEX hosting_usage_binding_expiry ON hosting_usage_bindings(tenant_id, valid_until) WHERE valid_until IS NOT NULL;

-- A proof must come from the durable machine while the start and incarnation
-- coexist. A usage record alone has no incarnation or effective instance.
CREATE TABLE hosting_usage_allocations (
    tenant_id text NOT NULL CHECK (tenant_id <> ''),
    meter_tenant_id text NOT NULL CHECK (meter_tenant_id <> ''),
    sandbox_id text NOT NULL CHECK (sandbox_id <> ''),
    incarnation text NOT NULL CHECK (incarnation <> ''),
    period_start timestamptz NOT NULL,
    allocation_id uuid NOT NULL DEFAULT gen_random_uuid(),
    basis text NOT NULL DEFAULT 'sandbox' CHECK (basis IN ('sandbox','preview')),
    machine_class text NOT NULL,
    cpu_millis bigint CHECK (cpu_millis > 0),
    memory_mib bigint CHECK (memory_mib > 0),
    disk_mib bigint CHECK (disk_mib >= 0),
    hourly_usd numeric CHECK (hourly_usd >= 0),
    period_end timestamptz,
    duration_seconds bigint CHECK (duration_seconds > 0),
    usage_record_id bigint,
    sandbox_charge_micros bigint CHECK (sandbox_charge_micros >= 0),
    gross_x3600 numeric CHECK (gross_x3600 >= 0),
    observed_at timestamptz NOT NULL,
    verified_through timestamptz NOT NULL,
    settled_at timestamptz,
    next_check timestamptz NOT NULL,
    network_cursor timestamptz,
    PRIMARY KEY (tenant_id, meter_tenant_id, sandbox_id, period_start),
    UNIQUE (tenant_id, allocation_id),
    UNIQUE (tenant_id, usage_record_id),
    CHECK (period_end IS NULL OR period_end > period_start),
    CHECK ((settled_at IS NULL) = (usage_record_id IS NULL)),
    CHECK ((settled_at IS NULL) = (sandbox_charge_micros IS NULL)),
    CHECK (settled_at IS NULL OR (basis = 'sandbox' AND period_end IS NOT NULL
        AND duration_seconds IS NOT NULL AND gross_x3600 IS NOT NULL))
);
CREATE INDEX hosting_usage_due ON hosting_usage_allocations(tenant_id, next_check, allocation_id);
CREATE INDEX hosting_usage_allocation_expiry ON hosting_usage_allocations(tenant_id, period_end);

CREATE TABLE hosting_usage_builds (
    tenant_id text NOT NULL CHECK (tenant_id <> ''),
    attempt_id uuid NOT NULL,
    project_id text NOT NULL CHECK (project_id <> ''),
    environment_id text NOT NULL CHECK (environment_id <> ''),
    component_id text NOT NULL CHECK (component_id <> ''),
    placement_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('app','worker')),
    release_id text NOT NULL CHECK (release_id <> ''),
    origin_id text NOT NULL CHECK (origin_id <> ''),
    origin_incarnation text NOT NULL CHECK (origin_incarnation <> ''),
    sandbox_id text NOT NULL CHECK (sandbox_id <> ''),
    incarnation text NOT NULL CHECK (incarnation <> ''),
    started_at timestamptz NOT NULL,
    ended_at timestamptz,
    completion_observed_at timestamptz,
    elapsed_ms bigint CHECK (elapsed_ms >= 0),
    outcome text NOT NULL DEFAULT 'running' CHECK (outcome IN ('running','succeeded','failed','canceled','incomplete')),
    verified_end boolean NOT NULL DEFAULT false,
    processed_at timestamptz,
    PRIMARY KEY (tenant_id, attempt_id),
    CHECK (ended_at IS NULL OR ended_at >= started_at),
    CHECK ((outcome IN ('running','incomplete')) = (ended_at IS NULL)),
    CHECK ((elapsed_ms IS NULL) = (ended_at IS NULL)),
    CHECK ((completion_observed_at IS NULL) = (ended_at IS NULL))
);
CREATE INDEX hosting_usage_pending_builds ON hosting_usage_builds(tenant_id, started_at, attempt_id)
    WHERE processed_at IS NULL;
CREATE INDEX hosting_usage_build_history ON hosting_usage_builds(tenant_id, project_id, started_at);
CREATE INDEX hosting_usage_build_expiry ON hosting_usage_builds(tenant_id, started_at);

-- Short-lived deduplication markers and verified machine counter pairs.
CREATE TABLE hosting_usage_readings (
    tenant_id text NOT NULL CHECK (tenant_id <> ''),
    kind text NOT NULL CHECK (kind IN ('network','database','bucket','domain','preview','transfer')),
    source_key text NOT NULL CHECK (source_key <> ''),
    generation text NOT NULL CHECK (generation <> ''),
    sampled_at timestamptz NOT NULL,
    value numeric(38,0),
    sent_bytes numeric(38,0) CHECK (sent_bytes >= 0),
    covered_ms bigint CHECK (covered_ms BETWEEN 1000 AND 75000),
    profile text,
    destinations jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(destinations) = 'array' AND jsonb_array_length(destinations) <= 200),
    quality text NOT NULL CHECK (quality IN ('measured','estimated','partial','unavailable')),
    received_at timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz,
    PRIMARY KEY (tenant_id, kind, source_key, generation, sampled_at)
);
CREATE INDEX hosting_usage_reading_expiry ON hosting_usage_readings(tenant_id, processed_at);
CREATE INDEX hosting_usage_pending_readings ON hosting_usage_readings(tenant_id, kind, sampled_at)
    WHERE processed_at IS NULL;

-- Only the open posting month can change. A correction keeps its original
-- usage month and price pin. No tentative price is materialized here.
CREATE TABLE hosting_usage_entries (
    tenant_id text NOT NULL CHECK (tenant_id <> ''),
    posted_month date NOT NULL CHECK (extract(day FROM posted_month) = 1),
    usage_month date NOT NULL CHECK (extract(day FROM usage_month) = 1 AND usage_month <= posted_month),
    source_key text NOT NULL CHECK (source_key <> ''),
    binding_id uuid NOT NULL,
    metric text NOT NULL CHECK (metric IN ('compute','compute.cpu','compute.memory','compute.sandbox_charge','build','network.rx','network.tx','network.coverage')),
    dimension text NOT NULL,
    project_id text NOT NULL CHECK (project_id <> ''),
    environment_id text NOT NULL CHECK (environment_id <> ''),
    component_id text NOT NULL CHECK (component_id <> ''),
    placement_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('sandbox','app','worker')),
    origin_id text NOT NULL CHECK (origin_id <> ''),
    origin_incarnation text NOT NULL CHECK (origin_incarnation <> ''),
    sandbox_id text NOT NULL CHECK (sandbox_id <> ''),
    incarnation text NOT NULL CHECK (incarnation <> ''),
    quantity numeric(38,0) NOT NULL,
    quality text NOT NULL CHECK (quality IN ('measured','estimated','partial','unavailable')),
    slice_start timestamptz NOT NULL,
    slice_end timestamptz NOT NULL CHECK (slice_end >= slice_start),
    active boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, source_key, binding_id, usage_month, metric, dimension, posted_month)
);
CREATE INDEX hosting_usage_project_report ON hosting_usage_entries(tenant_id, posted_month, project_id, environment_id, component_id);
CREATE INDEX hosting_usage_corrections ON hosting_usage_entries(tenant_id, posted_month, usage_month)
    WHERE usage_month < posted_month;

CREATE TABLE hosting_usage_periods (
    tenant_id text NOT NULL CHECK (tenant_id <> ''),
    month date NOT NULL CHECK (extract(day FROM month) = 1),
    started_at timestamptz NOT NULL,
    through timestamptz NOT NULL CHECK (through >= started_at),
    closed_at timestamptz,
    revision bigint NOT NULL DEFAULT 0,
    price_version bigint CHECK (price_version > 0),
    price_sha256 text CHECK (price_sha256 ~ '^[0-9a-f]{64}$'),
    machine_cursor text NOT NULL DEFAULT '',
    members_scanned boolean NOT NULL DEFAULT false,
    closing_cursor uuid,
    resumed_at timestamptz,
    gaps text[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (tenant_id, month),
    CHECK ((price_version IS NULL) = (price_sha256 IS NULL)),
    CHECK (closing_cursor IS NULL OR closed_at IS NULL),
    CHECK (price_version IS NULL OR closed_at IS NOT NULL),
    CHECK (started_at >= (month::timestamp AT TIME ZONE 'UTC')
        AND through <= ((month + interval '1 month') AT TIME ZONE 'UTC'))
);
CREATE UNIQUE INDEX hosting_usage_open_month ON hosting_usage_periods(tenant_id) WHERE closed_at IS NULL;
