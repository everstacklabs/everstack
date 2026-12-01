-- issue_github_links ties an Everstack issue to GitHub issues and pull
-- requests in the workspace's own repositories. Scoped per tenant like the
-- other issue tables; the tenant always comes from the request context.
-- installation_id and app_id record which GitHub App installation made or
-- verified the link, so later reads use that App and no other.
-- repository_id and issue_id are GitHub's stable ids; repository_full_name,
-- number, url, title, state and state_reason are what GitHub last returned.
-- state_reason 'moved' marks a link whose repository and number now answer
-- with another item; it is no longer refreshed.
CREATE TABLE IF NOT EXISTS issue_github_links (
    id                    UUID        PRIMARY KEY,
    tenant_id             TEXT        NOT NULL,
    fingerprint           TEXT        NOT NULL,
    installation_id       BIGINT      NOT NULL,
    app_id                BIGINT      NOT NULL,
    repository_id         BIGINT      NOT NULL,
    repository_full_name  TEXT        NOT NULL,
    issue_id              BIGINT      NOT NULL,
    number                INTEGER     NOT NULL,
    kind                  TEXT        NOT NULL,
    url                   TEXT        NOT NULL,
    title                 TEXT        NOT NULL DEFAULT '',
    state                 TEXT        NOT NULL,
    state_reason          TEXT        NOT NULL DEFAULT '',
    created_by            TEXT        NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_synced_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT issue_github_links_kind CHECK (kind IN ('issue', 'pull_request')),
    CONSTRAINT issue_github_links_state CHECK (state IN ('open', 'closed', 'merged')),
    CONSTRAINT issue_github_links_number CHECK (number > 0),
    -- One link per GitHub item, by GitHub's stable id: a transferred item
    -- keeps its id under a new repository and number.
    CONSTRAINT issue_github_links_unique UNIQUE (tenant_id, fingerprint, issue_id)
);

-- The detail page and the list rows read an issue's links.
CREATE INDEX IF NOT EXISTS idx_issue_github_links_tenant_fp
    ON issue_github_links (tenant_id, fingerprint, created_at);

-- Webhooks (a later phase) find links by installation, repository and number.
CREATE INDEX IF NOT EXISTS idx_issue_github_links_installation
    ON issue_github_links (installation_id, repository_id, number);
