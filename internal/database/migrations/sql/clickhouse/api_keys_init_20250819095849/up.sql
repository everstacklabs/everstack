-- write your UP migration SQL here
CREATE DATABASE IF NOT EXISTS everstack;

CREATE TABLE IF NOT EXISTS everstack.api_keys
(
    id String,
    name String,
    hash String,
    type String,
    user_id String,
    org_id String,
    created_at DateTime,
    updated_at DateTime,
    revoked UInt8 DEFAULT 0,
    revoked_at Nullable(DateTime)
)
ENGINE = MergeTree
ORDER BY (id);
