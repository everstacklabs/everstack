package alerts

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type emailQuotaStore interface {
	reserveEmail(ctx context.Context, tenantID, eventID, targetID string, recipients int, test bool) error
}

const reserveDailyEmail = `
	WITH utc_day AS (
		SELECT (COALESCE($2::timestamptz, statement_timestamp()) AT TIME ZONE 'UTC')::date AS day
	), prune AS (
		DELETE FROM alert_email_daily_quota USING utc_day
		WHERE tenant_id = $1 AND alert_email_daily_quota.day < utc_day.day - 2
	)
	INSERT INTO alert_email_daily_quota AS q (tenant_id, day, recipients)
	SELECT $1, day, $3 FROM utc_day WHERE $3 BETWEEN 1 AND $4
	ON CONFLICT (tenant_id, day) DO UPDATE
	SET recipients = q.recipients + EXCLUDED.recipients
	WHERE q.tenant_id = $1 AND q.recipients + EXCLUDED.recipients <= $4`

const reserveTestEmail = `
	INSERT INTO alert_email_test_quota AS q (tenant_id, recent_sends)
	VALUES ($1, ARRAY[COALESCE($2::timestamptz, statement_timestamp())])
	ON CONFLICT (tenant_id) DO UPDATE
	SET recent_sends = ARRAY(
		SELECT sent_at FROM unnest(q.recent_sends) AS sends(sent_at)
		WHERE sent_at > EXCLUDED.recent_sends[1] - interval '24 hours'
	) || EXCLUDED.recent_sends
	WHERE q.tenant_id = $1 AND (
		SELECT count(*) FROM unnest(q.recent_sends) AS sends(sent_at)
		WHERE sent_at > EXCLUDED.recent_sends[1] - interval '24 hours'
	) < $3`

func (s *PostgresStore) reserveEmail(ctx context.Context, tenantID, eventID, targetID string, recipients int, test bool) error {
	return s.reserveEmailAt(ctx, tenantID, eventID, targetID, recipients, test, nil)
}

// A quota reservation covers the entire target before any provider calls.
// Failed or ambiguous provider attempts still consume the reserved slots.
func (s *PostgresStore) reserveEmailAt(ctx context.Context, tenantID, eventID, targetID string, recipients int, test bool, at *time.Time) error {
	var refusal error
	err := database.RunWithTenant(ctx, s.db, tenantID, func(tx *sqlx.Tx) error {
		// Remember a daily refusal for this event and target so delivery
		// retries can still reach other targets without reserving here again.
		var track bool
		if _, err := uuid.Parse(eventID); err == nil {
			var refused bool
			err := tx.GetContext(ctx, &refused, `
				SELECT $3::uuid = ANY(email_quota_denied_targets)
				FROM alert_events WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, tenantID, eventID, targetID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if refused {
				return errEmailAlreadyRefused
			}
			track = err == nil
		}
		if test {
			result, err := tx.ExecContext(ctx, reserveTestEmail, tenantID, at, testEmailsPerDay)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrTestEmailLimit
			}
		}
		result, err := tx.ExecContext(ctx, reserveDailyEmail, tenantID, at, recipients, emailRecipientsPerDay)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n != 0 {
			return err
		}
		if test {
			// Roll back the test slot when the daily reservation fails.
			return errDailyEmailLimit
		}
		refusal = errDailyEmailLimit
		if track {
			_, err = tx.ExecContext(ctx, `
				UPDATE alert_events SET email_quota_denied_targets = array_append(email_quota_denied_targets, $3::uuid)
				WHERE tenant_id = $1 AND id = $2`, tenantID, eventID, targetID)
		}
		return err
	})
	if err != nil {
		return err
	}
	return refusal
}
