CREATE TABLE sandbox_app_release_logs (
    release_id text NOT NULL REFERENCES sandbox_app_releases(id) ON DELETE CASCADE,
    seq bigint GENERATED ALWAYS AS IDENTITY,
    phase text NOT NULL CHECK (phase IN ('checkout','build','start')),
    timestamp timestamptz NOT NULL,
    text text NOT NULL,
    PRIMARY KEY (release_id, seq)
);
