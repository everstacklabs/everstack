-- issue_labels holds free-form workspace labels on Issues, keyed by the
-- issue fingerprint and scoped per tenant like issue_states. One row per
-- (issue, label): adds and removes are single-row writes, so concurrent
-- edits never undo each other.
CREATE TABLE IF NOT EXISTS issue_labels (
    tenant_id    TEXT        NOT NULL,
    fingerprint  TEXT        NOT NULL,
    label        TEXT        NOT NULL,
    created_by   TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, fingerprint, label)
);

-- The label filter and the workspace autocomplete read by label.
CREATE INDEX IF NOT EXISTS idx_issue_labels_tenant_label ON issue_labels (tenant_id, label);
