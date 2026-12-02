package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// A NULL payload is an episode recorded for deduplication in an overflow
// summary. Only the summary and individual notifications enter the send queue.
func QueueIssueDelivery(ctx context.Context, tx *sqlx.Tx, id string, details Details) error {
	payload, err := json.Marshal(details)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE alert_events SET issue_payload=$2 WHERE id=$1`, id, payload)
	return err
}

const dueIssueEvent = `issue_payload IS NOT NULL AND notification_count = 0 AND delivery_attempts < 4
	AND created_at > NOW() - INTERVAL '1 hour'
	AND (last_notified_at IS NULL OR last_notified_at < NOW() - INTERVAL '55 seconds')`

func PendingIssueTenants(ctx context.Context, db *sqlx.DB) ([]string, error) {
	var tenants []string
	err := db.SelectContext(ctx, &tenants, `SELECT DISTINCT tenant_id FROM alert_events WHERE `+dueIssueEvent)
	return tenants, err
}

type IssueDelivery struct {
	AlertEventRecord
	Payload []byte `db:"issue_payload"`
}

// Claim one send immediately before dispatch. The lease exceeds the send
// and receipt budgets. An interrupted worker leaves later rows untouched.
func NextIssueDelivery(ctx context.Context, db *sqlx.DB, tenantID string) (*IssueDelivery, error) {
	var d IssueDelivery
	err := db.GetContext(ctx, &d, `
		UPDATE alert_events e SET delivery_attempts = e.delivery_attempts + 1, last_notified_at = NOW()
		FROM (SELECT id FROM alert_events WHERE tenant_id = $1 AND `+dueIssueEvent+`
			ORDER BY last_notified_at NULLS FIRST, created_at, id LIMIT 1 FOR UPDATE SKIP LOCKED) due
		WHERE e.id = due.id RETURNING `+alertEventColumnsAs+`, e.issue_payload`, tenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &d, err
}

func PruneIssueEvents(ctx context.Context, db sqlx.ExecerContext, olderThan time.Duration, limit int) error {
	_, err := db.ExecContext(ctx, `DELETE FROM alert_events WHERE id IN (
		SELECT id FROM alert_events WHERE subject <> '' AND (subject LIKE 'new:%' OR subject LIKE 'regressed:%'
		OR subject LIKE 'spike:%' OR subject LIKE 'issue_summary:%')
		AND fired_at < NOW() - make_interval(secs => $1) ORDER BY fired_at LIMIT $2)`, olderThan.Seconds(), limit)
	return err
}
