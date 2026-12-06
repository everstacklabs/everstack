package alerts

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
)

type incidentTransition struct {
	EventID  string `db:"event_id"`
	TargetID string `db:"target_id"`
	TenantID string `db:"tenant_id"`
	Action   string `db:"action"`
}

// Each claim grants one replica a lease longer than the bounded HTTP send.
// A failed request or gateway restart leaves the row available for retry.
func (s *PostgresStore) claimIncidentTransition(ctx context.Context) (*incidentTransition, error) {
	var next incidentTransition
	// The queue is shared by gateway workers across all tenants.
	err := database.RunWithBypass(ctx, s.db, func(tx *sqlx.Tx) error {
		return tx.GetContext(ctx, &next, `WITH due AS (
        SELECT event_id,target_id FROM alert_incident_transitions
        WHERE next_attempt_at<=now() AND expires_at>now()
        ORDER BY next_attempt_at LIMIT 1 FOR UPDATE SKIP LOCKED
    ) UPDATE alert_incident_transitions q SET next_attempt_at=now()+interval '1 minute'
      FROM due WHERE q.event_id=due.event_id AND q.target_id=due.target_id
      RETURNING q.event_id,q.target_id,q.tenant_id,q.action`)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &next, err
}

func DeliverIncidentTransitions(ctx context.Context, store *PostgresStore, n *NotificationRouter, gate TenantGate) {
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
				if err := deliverIncidentTransition(ctx, store, n, gate, next); err != nil {
					logger.WithError(err).Warn("alerts: incident transition pending")
				}
			}
		}
	}
}

func deliverIncidentTransition(ctx context.Context, store *PostgresStore, n *NotificationRouter, gate TenantGate, next *incidentTransition) error {
	target, err := store.GetNotificationTarget(ctx, next.TargetID, next.TenantID)
	if err != nil {
		return err
	}
	if target != nil && target.Enabled && target.TargetType == "pagerduty" {
		if gate != nil {
			ok, err := gate(ctx, next.TenantID)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
		}
		if err := CheckTargetType(ctx, target.TenantID, target.TargetType); err != nil {
			return err
		}
		if err := n.sendNative(ctx, target, "", "info", next.Action, next.EventID); err != nil {
			return err
		}
	}
	// A resolve queued during an acknowledge must survive this completion.
	return database.RunWithTenant(ctx, store.db, next.TenantID, func(tx *sqlx.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM alert_incident_transitions WHERE event_id=$1 AND target_id=$2 AND tenant_id=$3 AND action=$4`, next.EventID, next.TargetID, next.TenantID, next.Action)
		return err
	})
}
