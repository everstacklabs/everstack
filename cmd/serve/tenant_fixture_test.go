package serve

import (
	_ "github.com/jackc/pgx/v5/stdlib"
)

const resourcePlatformSchema = `
CREATE SCHEMA everstack;
CREATE TABLE everstack.organizations (id UUID PRIMARY KEY, plan_tier VARCHAR(50) NOT NULL DEFAULT 'free');
CREATE TABLE everstack.managed_instances (id UUID PRIMARY KEY, organization_id UUID NOT NULL, deleted_at TIMESTAMPTZ);
CREATE TABLE everstack.tenant_config (instance_id UUID PRIMARY KEY, organization_id UUID NOT NULL);
`

const (
	resOrgA      = "aaaaaaaa-0000-4000-8000-00000000000a"
	resInstA     = "aaaaaaaa-0000-4000-8000-0000000000a1" // second alias of A (managed instance)
	resOrgB      = "bbbbbbbb-0000-4000-8000-00000000000b"
	resTenantB   = "bbbbbbbb-0000-4000-8000-0000000000b1" // B's only usage alias (tenant_config)
	resOrgC      = "cccccccc-0000-4000-8000-00000000000c" // owns nothing: all zeros
	resOrphan    = "dddddddd-0000-4000-8000-00000000000d" // maps to no organization
	resContested = "eeeeeeee-0000-4000-8000-00000000000e" // claimed by A and B
)
