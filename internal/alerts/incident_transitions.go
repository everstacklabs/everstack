package alerts

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type incidentTransition struct {
	EventID  string `db:"event_id"`
	TargetID string `db:"target_id"`
	TenantID string `db:"tenant_id"`
	Action   string `db:"action"`
	Incident string `db:"incident"`
}

var errIncidentClosed = errors.New("alert incident is no longer firing")

// Hold the event lock through the bounded trigger request so an acknowledgement
// or resolution cannot decide which incidents to queue before the send finishes.
func (n *NotificationRouter) sendIncidentTrigger(ctx context.Context, target *NotificationTargetRecord, message, severity, eventID, incident string) error {
	s, ok := n.store.(*PostgresStore)
	_, idErr := uuid.Parse(eventID)
	if target.TargetType != "pagerduty" || !ok || idErr != nil {
		return n.sendNative(ctx, target, message, severity, "trigger", incident)
	}
	var sendErr error
	err := database.RunWithTenant(ctx, s.db, target.TenantID, func(tx *sqlx.Tx) error {
		var status string
		err := tx.GetContext(ctx, &status, "SELECT status FROM alert_events WHERE id=$1 AND tenant_id=$2 FOR UPDATE", eventID, target.TenantID)
		if err != nil {
			return err
		}
		if status != "firing" {
			return errIncidentClosed
		}
		sendErr = n.sendNative(ctx, target, message, severity, "trigger", incident)
		// Record the attempt even when the send fails: PagerDuty may have
		// accepted a trigger whose response timed out. A receipt queues the
		// resolve later, and PagerDuty ignores a resolve for an unknown dedup
		// key, so an extra receipt is harmless while a missing one leaves the
		// incident open.
		_, err = tx.ExecContext(ctx, `
			UPDATE alert_events SET pagerduty_triggered_targets = array_append(pagerduty_triggered_targets, $3::uuid)
			WHERE id = $1 AND tenant_id = $2 AND NOT ($3::uuid = ANY(pagerduty_triggered_targets))`,
			eventID, target.TenantID, target.ID)
		return err
	})
	if err != nil {
		return err
	}
	return sendErr
}

// Each claim grants one replica a lease longer than the bounded HTTP send.
// A failed request or gateway restart leaves the row available for retry.
func (s *PostgresStore) claimIncidentTransition(ctx context.Context) (*incidentTransition, error) {
	var next incidentTransition
	// The queue is shared by gateway workers across all tenants.
	err := database.RunWithBypass(ctx, s.db, func(tx *sqlx.Tx) error {
		return tx.GetContext(ctx, &next, `WITH due AS (
        SELECT q.event_id,q.target_id,q.tenant_id,
            CASE WHEN e.subject = '' THEN e.id::text ELSE e.alert_rule_id::text || ':' || e.id::text END AS incident
        FROM alert_incident_transitions q
        JOIN alert_events e ON e.id=q.event_id AND e.tenant_id=q.tenant_id
        WHERE q.next_attempt_at<=now() AND q.expires_at>now()
        ORDER BY q.next_attempt_at LIMIT 1 FOR UPDATE OF q SKIP LOCKED
    ) UPDATE alert_incident_transitions q SET next_attempt_at=now()+interval '1 minute'
      FROM due WHERE q.event_id=due.event_id AND q.target_id=due.target_id AND q.tenant_id=due.tenant_id
      RETURNING q.event_id,q.target_id,q.tenant_id,q.action,due.incident`)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &next, err
}

func DeliverIncidentTransitions(ctx context.Context, store *PostgresStore, n *NotificationRouter) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-prune.C:
			// Retention applies across every tenant in the worker queue.
			if err := database.RunWithBypass(ctx, store.db, func(tx *sqlx.Tx) error {
				_, err := tx.ExecContext(ctx, "DELETE FROM alert_incident_transitions WHERE expires_at<=now()")
				return err
			}); err != nil {
				logger.WithError(err).Warn("alerts: pruning incident transitions")
			}
		case <-ticker.C:
			for i := 0; i < 32; i++ {
				next, err := store.claimIncidentTransition(ctx)
				if err != nil {
					logger.WithError(err).Warn("alerts: claiming incident transition")
					break
				}
				if next == nil {
					break
				}
				if err := deliverIncidentTransition(ctx, store, n, next); err != nil {
					logger.WithError(err).Warn("alerts: incident transition pending")
				}
			}
		}
	}
}

func deliverIncidentTransition(ctx context.Context, store *PostgresStore, n *NotificationRouter, next *incidentTransition) error {
	target, err := store.GetNotificationTarget(ctx, next.TargetID, next.TenantID)
	if err != nil {
		return err
	}
	// The queue contains acknowledgements and resolutions only. A target
	// disabled since the trigger must still receive its incident transition.
	if target != nil && target.TargetType == "pagerduty" {
		if err := n.sendNative(ctx, target, "", "info", next.Action, next.Incident); err != nil {
			return err
		}
	}
	// A resolve queued during an acknowledge must survive this completion.
	return database.RunWithTenant(ctx, store.db, next.TenantID, func(tx *sqlx.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM alert_incident_transitions WHERE event_id=$1 AND target_id=$2 AND tenant_id=$3 AND action=$4`, next.EventID, next.TargetID, next.TenantID, next.Action)
		return err
	})
}
