-- A running allocation keeps the terms in force at opening. Rows already
-- open during upgrade acquire terms at their first successful observation.
ALTER TABLE sandbox_instances ADD COLUMN billing_terms jsonb
    CHECK (billing_terms IS NULL OR jsonb_typeof(billing_terms) = 'object');

-- Old workers and recovery paths can still write lifecycle state. Prevent
-- refreshes of the same allocation from repricing it, and clear the quote
-- on close so a wake of the same sandbox id can pick up a new price.
CREATE FUNCTION preserve_sandbox_compute_terms() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.billing_started_at IS NULL THEN
        NEW.billing_terms := NULL;
    ELSIF OLD.billing_started_at = NEW.billing_started_at
          AND OLD.billing_terms IS NOT NULL THEN
        NEW.billing_terms := OLD.billing_terms;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER preserve_sandbox_compute_terms
    BEFORE UPDATE OF billing_started_at, billing_terms ON sandbox_instances
    FOR EACH ROW EXECUTE FUNCTION preserve_sandbox_compute_terms();
