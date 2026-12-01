-- alert_events.subject says what an event is about within its rule: '' for
-- a metric rule (one event per rule, as before), an issue fingerprint key
-- for issue alerts ('new:<fp>', 'regressed:<fp>:<resolved_at>',
-- 'spike:<fp>:<hour>'), or the eval run for eval regressions.
--
-- Rolling deploys: pods must already read alert_events through explicit
-- column lists (the release before this one) or their reads fail on the
-- new column.
ALTER TABLE alert_events ADD COLUMN IF NOT EXISTS subject TEXT NOT NULL DEFAULT '';

-- The migration runs in one transaction. Hold off writers until the indexes
-- exist, so no duplicate can slip in between the dedupe and the index.
LOCK TABLE alert_events IN SHARE ROW EXCLUSIVE MODE;

-- A rule may hold one active (firing or acknowledged) event per subject.
-- Older releases could leave several (a regression event never resolves and
-- every regression added one). Keep the newest active event per rule and
-- subject and resolve the rest, so the unique index can be built.
UPDATE alert_events
SET status = 'resolved',
    resolved_at = COALESCE(resolved_at, NOW()),
    updated_at = NOW()
WHERE id IN (
    SELECT id FROM (
        SELECT id, row_number() OVER (
            PARTITION BY alert_rule_id, subject
            ORDER BY fired_at DESC, created_at DESC, id DESC
        ) AS rn
        FROM alert_events
        WHERE status IN ('firing', 'acknowledged')
    ) ranked
    WHERE ranked.rn > 1
);

-- Claim, then notify: an evaluator inserts the event with ON CONFLICT DO
-- NOTHING and notifies only when its insert won, so two replicas evaluating
-- the same rule send one notification.
CREATE UNIQUE INDEX IF NOT EXISTS uq_alert_events_active_subject
    ON alert_events (alert_rule_id, subject)
    WHERE status IN ('firing', 'acknowledged');

-- A keyed subject is one episode (an issue first seen, one regression, one
-- spike hour, one eval run) and is notified once, whatever its status. Issue
-- events are stored resolved (one-shot), so the active index alone could
-- not stop the same episode from being claimed twice.
CREATE UNIQUE INDEX IF NOT EXISTS uq_alert_events_keyed_subject
    ON alert_events (alert_rule_id, subject)
    WHERE subject <> '';
