-- issue_comments holds discussion on Issues. Kept apart from issue_activity
-- so edits and deletes never rewrite history rows. A delete clears the body
-- for good and sets deleted_at; the row stays as the timeline's marker.
-- author_display is the author's name or email captured at write time, for
-- display only; authorship is author_id.
CREATE TABLE IF NOT EXISTS issue_comments (
    id              UUID        PRIMARY KEY,
    tenant_id       TEXT        NOT NULL,
    fingerprint     TEXT        NOT NULL,
    author_id       TEXT        NOT NULL,
    author_display  TEXT        NOT NULL DEFAULT '',
    body            TEXT        NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ,
    CONSTRAINT issue_comments_body_length CHECK (char_length(body) <= 10000)
);

CREATE INDEX IF NOT EXISTS idx_issue_comments_tenant_fp
    ON issue_comments (tenant_id, fingerprint, created_at);
