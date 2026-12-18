SET LOCAL lock_timeout = '5s';

-- A managed GitHub App can be shared by sibling instances. Only one may
-- claim this repository and branch. Different installations cannot bypass it.
CREATE TABLE hosting_push_sources (
    tenant_id          text NOT NULL CHECK (tenant_id <> ''),
    source_id          uuid NOT NULL DEFAULT gen_random_uuid(),
    organization_id    text NOT NULL CHECK (organization_id <> ''),
    github_tenant_key  text NOT NULL CHECK (github_tenant_key IN (tenant_id, organization_id)),
    app_id             bigint NOT NULL CHECK (app_id > 0),
    installation_id    bigint NOT NULL CHECK (installation_id > 0),
    repository_id      bigint NOT NULL CHECK (repository_id > 0),
    full_name          text NOT NULL CHECK (full_name <> ''),
    branch             text NOT NULL CHECK (branch <> ''),
    next_check_at      timestamptz NOT NULL DEFAULT now(),
    last_check_at      timestamptz,
    delivery_id        text,
    PRIMARY KEY (tenant_id, source_id),
    UNIQUE (github_tenant_key, repository_id, branch)
);
CREATE INDEX hosting_push_due_sources ON hosting_push_sources (tenant_id, next_check_at);

CREATE TABLE hosting_push_rules (
    tenant_id           text NOT NULL,
    rule_id             uuid NOT NULL DEFAULT gen_random_uuid(),
    source_id           uuid,
    placement_id        uuid NOT NULL,
    project_id          text NOT NULL,
    environment_id      text NOT NULL,
    app_label           text NOT NULL,
    sandbox_id          text NOT NULL,
    incarnation         text NOT NULL,
    enabled             boolean NOT NULL DEFAULT false,
    revision            bigint NOT NULL CHECK (revision > 0),
    enabled_by          text NOT NULL CHECK (enabled_by <> ''),
    membership_id       uuid NOT NULL,
    approved_role       text NOT NULL CHECK (approved_role IN ('owner','admin')),
    enabled_at          timestamptz NOT NULL DEFAULT now(),
    confirmed_at        timestamptz NOT NULL,
    disabled_by         text,
    disabled_at         timestamptz,
    approved_release_id text NOT NULL,
    settings_digest     text NOT NULL CHECK (length(settings_digest) = 64),
    variable_version    text NOT NULL,
    service_ids         text[] NOT NULL DEFAULT '{}',
    port_a              integer NOT NULL CHECK (port_a BETWEEN 1024 AND 65535 AND port_a <> 8080),
    port_b              integer NOT NULL CHECK (port_b BETWEEN 1024 AND 65535 AND port_b <> 8080 AND port_b <> port_a),
    last_tip            text,
    desired_run_id      uuid,
    blocked_reason      text NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, rule_id),
    UNIQUE (tenant_id, placement_id),
    UNIQUE (tenant_id, app_label),
    FOREIGN KEY (tenant_id, source_id) REFERENCES hosting_push_sources (tenant_id, source_id),
    FOREIGN KEY (tenant_id, placement_id) REFERENCES hosting_placements (tenant_id, placement_id) ON DELETE CASCADE,
    CHECK (NOT enabled OR (source_id IS NOT NULL AND disabled_at IS NULL AND disabled_by IS NULL))
);
CREATE INDEX hosting_push_subscribers ON hosting_push_rules (tenant_id, source_id);

-- Only an admitted run owns a release. History pruning must not remove
-- the observation, consume another attempt or make the same tip new again.
CREATE TABLE hosting_push_runs (
    tenant_id           text NOT NULL,
    run_id              uuid NOT NULL DEFAULT gen_random_uuid(),
    rule_id             uuid NOT NULL,
    rule_revision       bigint NOT NULL CHECK (rule_revision > 0),
    sha                 text NOT NULL CHECK (sha ~ '^[0-9a-f]{40}$'),
    state               text NOT NULL CHECK (state IN ('waiting','in_flight','superseded','failed','served')),
    reason              text NOT NULL DEFAULT '',
    attempts            integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    retry_deadline      timestamptz,
    next_attempt_at     timestamptz NOT NULL DEFAULT now(),
    expected_active_id  text NOT NULL,
    release_id          text UNIQUE REFERENCES sandbox_app_releases (id) ON DELETE SET NULL,
    created_at          timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, run_id),
    FOREIGN KEY (tenant_id, rule_id) REFERENCES hosting_push_rules (tenant_id, rule_id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX hosting_push_waiting ON hosting_push_runs (tenant_id, rule_id) WHERE state='waiting';
CREATE UNIQUE INDEX hosting_push_in_flight ON hosting_push_runs (tenant_id, rule_id) WHERE state='in_flight';
CREATE INDEX hosting_push_due_runs ON hosting_push_runs (tenant_id, next_attempt_at) WHERE state='waiting';
CREATE INDEX hosting_push_run_rule ON hosting_push_runs (tenant_id, rule_id, created_at DESC);

-- Audit is append-only. Keep original IDs even if a placement is removed
-- or the release falls out of history. No secrets or webhook payloads.
CREATE TABLE hosting_push_events (
    tenant_id      text NOT NULL CHECK (tenant_id <> ''),
    event_id       uuid NOT NULL DEFAULT gen_random_uuid(),
    occurred_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    project_id     text NOT NULL,
    environment_id text NOT NULL,
    placement_id   uuid NOT NULL,
    sandbox_id     text NOT NULL,
    incarnation    text NOT NULL,
    app_label      text NOT NULL,
    actor_id       text NOT NULL,
    approver_id    text NOT NULL,
    trigger_kind   text NOT NULL,
    delivery_id    text,
    source_id      uuid,
    branch         text NOT NULL,
    repository_id  bigint,
    rule_id        uuid NOT NULL,
    rule_revision  bigint NOT NULL,
    run_id         uuid,
    attempt        integer NOT NULL DEFAULT 0,
    release_id     text,
    sha            text NOT NULL DEFAULT '',
    transition     text NOT NULL,
    reason         text NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, event_id)
);
CREATE INDEX hosting_push_feed ON hosting_push_events (tenant_id, project_id, environment_id, occurred_at DESC, event_id DESC);
CREATE INDEX hosting_push_app_events ON hosting_push_events (tenant_id, placement_id, occurred_at DESC, event_id DESC);
