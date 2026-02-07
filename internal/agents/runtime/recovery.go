package runtime

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// FailOrphanedSessions marks sessions that were running on this instance
// before a crash as failed. Since the goroutine state is lost, these sessions
// cannot be resumed; the client can re-issue RunTurn to start from the last
// checkpoint.
func FailOrphanedSessions(db *sqlx.DB, instanceID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := db.ExecContext(ctx,
		`UPDATE everstack.agent_sessions
		 SET status = 'failed', completed_at = NOW()
		 WHERE instance_id = $1
		   AND status IN ('running', 'waiting_for_approval')`,
		instanceID)
	if err != nil {
		logger.WithError(err).Warn("recovery: failed to mark orphaned sessions")
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		logger.WithFields("failed_sessions", n, "instance_id", instanceID).
			Info("recovery: marked orphaned sessions as failed")
	}
}
