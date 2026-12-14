package runtime

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/jmoiron/sqlx"
)

// FailOrphanedSessions marks sessions that were running on this instance
// before a crash as failed and resets their persistent agents to idle.
func FailOrphanedSessions(db *sqlx.DB, instanceID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var ids []string
	if err := db.SelectContext(ctx, &ids, `
  SELECT id FROM agent_sessions WHERE instance_id = $1
  AND status IN ('running','waiting_for_approval')`, instanceID); err != nil {
		logger.WithError(err).Warn("recovery: failed to query orphaned sessions")
		return
	}
	for _, id := range ids {
		if err := failOrphanedSession(ctx, db, instanceID, id); err != nil {
			logger.WithFields("session_id", id, "error", err.Error()).Warn("recovery: failed to persist interrupted turn")
		}
	}
}

func failOrphanedSession(ctx context.Context, db *sqlx.DB, instanceID, id string) error {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Recheck ownership under the same parent lock used by turn completion.
	var agent sql.NullString
	err = tx.GetContext(ctx, &agent, `
  UPDATE agent_sessions SET status='failed', completed_at=NOW()
  WHERE instance_id=$1 AND id=$2 AND status IN ('running','waiting_for_approval')
  RETURNING agent_id`, instanceID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	// The placeholder has no usage. Do not fabricate an inference receipt.
	if _, err := tx.ExecContext(ctx, `
  INSERT INTO agent_session_turns (session_id, turn_number, user_input, assistant_output, tool_calls, status, created_at)
  SELECT $1, COALESCE(MAX(turn_number),0)+1, '', '[interrupted by server restart]', '[]', 'failed', NOW()
  FROM agent_session_turns WHERE session_id=$1`, id); err != nil {
		return err
	}
	if err := database.RecountSessionTx(ctx, tx, id); err != nil {
		return err
	}
	if agent.Valid && agent.String != "" {
		if _, err := tx.ExecContext(ctx, `
   UPDATE agent_definitions SET lifecycle_status='idle', updated_at=NOW()
   WHERE id=$1 AND lifecycle_status='running'`, agent.String); err != nil {
			return err
		}
	}
	return tx.Commit()
}
