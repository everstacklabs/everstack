-- Rollback Rich Tracing Extensions

-- Drop materialized view
DROP VIEW IF EXISTS everstack.trace_details_view;

-- Drop scores table
DROP TABLE IF EXISTS everstack.otel_trace_scores;

-- Remove added indexes from base traces table
ALTER TABLE everstack.otel_traces DROP INDEX IF EXISTS idx_user_id;
ALTER TABLE everstack.otel_traces DROP INDEX IF EXISTS idx_session_id;
ALTER TABLE everstack.otel_traces DROP INDEX IF EXISTS idx_model;
ALTER TABLE everstack.otel_traces DROP INDEX IF EXISTS idx_observation_type;


