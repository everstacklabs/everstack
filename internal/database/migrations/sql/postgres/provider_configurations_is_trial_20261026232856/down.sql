SET LOCAL lock_timeout = '5s';

DROP INDEX IF EXISTS provider_configurations_trial_unique;
ALTER TABLE provider_configurations
    DROP CONSTRAINT IF EXISTS provider_configurations_trial_unowned;
ALTER TABLE provider_configurations
    DROP COLUMN IF EXISTS is_trial;
