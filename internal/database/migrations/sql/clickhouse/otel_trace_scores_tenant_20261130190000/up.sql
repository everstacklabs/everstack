-- Scores get an explicit owner. Readers scoped otel_trace_scores by the
-- Environment column, which only the agent autoscorer filled with the tenant;
-- the sampling runner wrote the trace's deployment environment there and the
-- score API left it empty. The recorder now stamps TenantId from server-side
-- context; see scores.TenantFilter for how rows written before this column
-- are read.
ALTER TABLE otel_trace_scores ADD COLUMN IF NOT EXISTS TenantId LowCardinality(String) DEFAULT '' CODEC(ZSTD(1));
