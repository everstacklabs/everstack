-- One compact row per active organization-minute. Each flush appends
-- second-resolution counts and its retry identity together. Only the two
-- boundary hours of a reporting window need these details. Historical hours
-- without observations retain their original hour-start attribution.
CREATE TABLE IF NOT EXISTS everstack.inference_usage_minutes (
    organization_id TEXT NOT NULL,
    minute_start TIMESTAMPTZ NOT NULL,
    batches UUID[] NOT NULL,
    seconds SMALLINT[] NOT NULL,
    requests BIGINT[] NOT NULL,
    input_tokens BIGINT[] NOT NULL,
    output_tokens BIGINT[] NOT NULL,
    PRIMARY KEY (organization_id, minute_start),
    CHECK (0 <= ALL(seconds) AND 59 >= ALL(seconds)
       AND 0 <= ALL(requests) AND 0 <= ALL(input_tokens) AND 0 <= ALL(output_tokens)),
    CHECK (cardinality(seconds) > 0 AND cardinality(seconds) = cardinality(requests)
       AND cardinality(seconds) = cardinality(input_tokens)
       AND cardinality(seconds) = cardinality(output_tokens))
);
