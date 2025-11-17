-- Rollback Enhanced Observability System

-- Drop views first (they depend on tables)
DROP VIEW IF EXISTS everstack.performance_breakdown_view;
DROP VIEW IF EXISTS everstack.enhanced_observations_view;

-- Drop materialized views
DROP VIEW IF EXISTS everstack.step_execution_mv;
DROP VIEW IF EXISTS everstack.workflow_performance_mv;
DROP VIEW IF EXISTS everstack.trace_analytics_mv;

-- Drop new tables
DROP TABLE IF EXISTS everstack.otel_workflow_metadata;
DROP TABLE IF EXISTS everstack.otel_resource_metrics;
DROP TABLE IF EXISTS everstack.otel_performance_metrics;
DROP TABLE IF EXISTS everstack.otel_observation_io;

-- Remove indexes from otel_traces (ClickHouse doesn't support DROP INDEX directly)
-- Note: Indexes will be removed when columns are dropped

-- Remove enhanced columns from otel_traces
ALTER TABLE everstack.otel_traces 
  DROP COLUMN IF EXISTS ObservationType;

ALTER TABLE everstack.otel_traces 
  DROP COLUMN IF EXISTS NodeName;

ALTER TABLE everstack.otel_traces 
  DROP COLUMN IF EXISTS StepNumber;

