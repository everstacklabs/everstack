-- One set of sandbox and browser ledgers per regional gateway database.
-- All replicas and replacements must report it under the same identity.
CREATE TABLE IF NOT EXISTS shared_compute_source (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
    source_id TEXT NOT NULL CHECK (
        source_id = 'shared-sandbox-plane' OR source_id LIKE 'shared-sandbox-plane:%'
    ),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
