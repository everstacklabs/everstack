-- Include windows spanning midnight without scanning other tenants.
CREATE INDEX IF NOT EXISTS sandbox_usage_tenant_window_idx
  ON sandbox_usage_records (tenant_id, period_end, period_start);
