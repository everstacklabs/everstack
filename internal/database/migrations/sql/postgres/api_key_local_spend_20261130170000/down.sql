-- Preserve authoritative budgets and pending/settled usage on rollback. An old
-- gateway does not enforce these rows; drain it before downgrading. Dropping
-- them silently would erase budgets and reopen exhausted keys after an upgrade.
SELECT 1;
