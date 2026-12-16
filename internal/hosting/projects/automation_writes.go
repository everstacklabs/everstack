package projects

import (
	"context"
	"errors"

	"github.com/jmoiron/sqlx"
)

// New jobs are bound to an owned machine and session. Existing jobs are
// addressed by their tenant-scoped ID, never by a caller-supplied machine.
type AutomationTarget struct {
	SandboxID, SessionID string
	ID                   int64
	Webhook, Remove      bool
}

// A member can pass admission just before placement. Serialize the actual
// write with confirmation, then check the committed placement on a fresh
// snapshot. Run counts and last-run timestamps do not change the definition.
func (s *Store) WriteAutomation(ctx context.Context, db *sqlx.DB, tenant string, target AutomationTarget, write func(sqlx.ExtContext) error) error {
	if s.For(tenant) == nil {
		return write(db)
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return errAccessUnavailable
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, lockDeployment, tenant); err != nil {
		return errAccessUnavailable
	}
	switch {
	case target.SandboxID != "":
		err = s.checkTargetsTx(ctx, tx.Tx, tenant, MachineWrite, `SELECT m.id FROM (
 SELECT $2::text AS sandbox_id,$3::text AS session_id`+jobTargets, target.SandboxID, target.SessionID)
	case target.Webhook:
		err = s.checkTargetsTx(ctx, tx.Tx, tenant, MachineDestroy, webhookTargets, target.ID)
	default:
		err = s.checkTargetsTx(ctx, tx.Tx, tenant, writeOp(target.Remove), cronTargets, target.ID)
	}
	if errors.Is(err, ErrForbidden) {
		return ErrForbidden
	}
	if err != nil {
		return errAccessUnavailable
	}
	if err = write(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return errAccessUnavailable
	}
	return nil
}
