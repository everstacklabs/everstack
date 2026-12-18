DROP TRIGGER IF EXISTS preserve_sandbox_compute_terms ON sandbox_instances;
DROP FUNCTION IF EXISTS preserve_sandbox_compute_terms();
ALTER TABLE sandbox_instances DROP COLUMN IF EXISTS billing_terms;
