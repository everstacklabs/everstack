-- Minimal test doubles for requests made by the public gateway tests.
-- Run only on the disposable self-hosted database created by sessionlivetest.
ALTER TABLE everstack.sessions
    ADD COLUMN identity_provider text,
    ADD COLUMN identity_session_id text,
    ADD CONSTRAINT sessions_identity_pair CHECK (
        (identity_provider IS NULL AND identity_session_id IS NULL)
        OR (COALESCE(trim(identity_provider), '') <> '' AND COALESCE(trim(identity_session_id), '') <> '')
    );
CREATE SCHEMA identity;
CREATE TABLE identity."user" (id text PRIMARY KEY, name text, email text, "emailVerified" boolean);
CREATE TABLE identity.session (id text PRIMARY KEY, "expiresAt" timestamptz, token text, "updatedAt" timestamptz, "userId" text);
CREATE TABLE everstack.identity_links (user_id uuid, provider text, provider_subject text, email_at_link text);

ALTER TABLE everstack.organizations ADD COLUMN plan_tier text NOT NULL DEFAULT 'free';
ALTER TABLE everstack.organizations ADD COLUMN access_enforcement text CHECK (access_enforcement IN ('shadow', 'enforce'));
CREATE TABLE everstack.workspaces (id uuid PRIMARY KEY, organization_id uuid, slug text, name text, gateway_url text);
CREATE TABLE everstack.managed_instances (
    id uuid PRIMARY KEY, organization_id uuid, workspace_id uuid, slug text, org_slug text, region text,
    status text, version text, gateway_url text, backend_type text, db_schema_name text, deleted_at timestamptz,
    paused_at timestamptz, paused_reason text
);
CREATE TABLE everstack.tenant_config (
    instance_id uuid PRIMARY KEY, organization_id uuid, workspace_id uuid, slug text, org_slug text,
    schema_name text, gateway_url text, region text, plan_tier text, m2m_signing_key text, api_key_hash_secret text,
    status text NOT NULL DEFAULT 'active', paused_at timestamptz, paused_reason text
);
CREATE TABLE everstack.hosting_bucket_registrations (
    instance_id uuid PRIMARY KEY, organization_id uuid, workspace_id uuid, gateway_id text, cell_id text,
    cell_bucket text, request_id uuid, requested_by uuid, membership_id uuid, requested_at timestamptz, drained_at timestamptz
);
CREATE TABLE everstack.org_roles (id uuid, organization_id uuid, name text, permissions text[]);
CREATE TABLE everstack.org_access_bindings (organization_id uuid, user_id uuid, builtin_role text, role_id uuid, workspace_id uuid);
CREATE TABLE everstack.org_access_exclusions (organization_id uuid, user_id uuid, workspace_id uuid);
CREATE TABLE everstack.user_bans (user_id uuid, email_lower text, reason text, created_by text, lifted_at timestamptz, lifted_by text);
CREATE TABLE everstack.organization_suspensions (organization_id uuid, reason text, created_by text, lifted_at timestamptz, lifted_by text);

-- The default binding used by the gateway's permission tests. An explicit
-- exclusion or a scoped grant can override it.
CREATE FUNCTION everstack.fixture_binding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO everstack.org_access_bindings (organization_id, builtin_role) VALUES (NEW.id, 'org_role');
    RETURN NEW;
END;
$$;
CREATE TRIGGER fixture_binding AFTER INSERT ON everstack.organizations
    FOR EACH ROW EXECUTE FUNCTION everstack.fixture_binding();
