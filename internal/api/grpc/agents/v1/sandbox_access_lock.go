package v1

import (
	"context"
	"database/sql"
	"errors"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jackc/pgx/v5/pgconn"
)

// Fence stop, revive and desktop input. For a write also lock the origin
// against placement, then decide production access on a fresh snapshot.
// Holding the tenant grouping lock across guest calls would block unrelated apps.
func (s *Server) accessTarget(ctx context.Context, tx *sql.Tx, owner string, inst *sandbox.Instance, guard bool) (string, bool, error) {
	const target = `SELECT lifecycle_state,
 COALESCE(config->>'network_mode','') IN ('','allow','cloud-internet')
 AND COALESCE(config->>'network_block_all','false') <> 'true'
 AND COALESCE(config->'env_vars'->>'SANDBOX_NETWORK_BLOCK_ALL','') <> '1'
 FROM sandbox_instances WHERE id=$2 AND tenant_id=$1 AND COALESCE(NULLIF(instance_id,''),tenant_id)=$1
 AND destroyed_at IS NULL AND desired_state=lifecycle_state
 AND ((lifecycle_state='running' AND status='running' AND NULLIF(workspace_run_id,'') IS NOT NULL)
 OR lifecycle_state IN ('sleeping','archived'))`
	const lock = ` FOR UPDATE NOWAIT`
	query := target
	row := s.db.QueryRowContext
	if tx != nil {
		row = tx.QueryRowContext
		if guard {
			query += ` AND $2 = ANY(` + projects.AccessTargetIDs + `)`
		}
		query += lock
	}
	var state string
	var internet bool
	err := row(ctx, query, owner, inst.ID).Scan(&state, &internet)
	busy := err != nil && !errors.Is(err, sql.ErrNoRows)
	if guard {
		if busy {
			var problem *pgconn.PgError
			if !errors.As(err, &problem) || problem.Code != "55P03" {
				return "", false, productionError(err)
			}
			// NOWAIT aborts the transaction. Check disclosure permissions
			// outside it before reporting contention. No action can follow.
			_ = tx.Rollback()
			tx = nil
		}
		if denied := s.checkSelectedMachineTx(ctx, tx, owner, inst.ID, inst.Config.SessionID, false); denied != nil {
			return "", false, productionError(denied)
		}
		if !s.sandboxMgr.CanAccessMachine(ctx, owner, inst.ID) {
			return "", false, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
		}
	}
	if busy {
		return "", false, connect.NewError(connect.CodeAborted, errors.New("sandbox busy. Try again"))
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, connect.NewError(connect.CodeFailedPrecondition, errors.New("wait for the sandbox to finish changing state"))
	}
	return state, internet, nil
}
