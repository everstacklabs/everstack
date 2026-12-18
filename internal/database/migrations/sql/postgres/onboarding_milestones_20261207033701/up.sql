-- Latched, tenant-scoped onboarding milestones.
CREATE TABLE IF NOT EXISTS onboarding_milestones (
    tenant_id TEXT NOT NULL,
    milestone VARCHAR(48) NOT NULL,
    first_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    detail JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (tenant_id, milestone)
);
