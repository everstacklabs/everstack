// Package lifecycle implements the async sandbox lifecycle reconciler.
//
// Architecture overview lives in docs/design/sandbox-reconciler.md. The
// short version: CreateSandbox writes a `pending` row and returns in
// <50ms; a leader-elected loop in this package picks up due rows, drives
// them through a pure state-machine `step()` function, and writes back.
// Reads are pure SELECTs; the in-memory map in internal/sandbox keeps
// existing fast-path callers working but is no longer the source of
// truth for whether a sandbox is alive.
//
// Package name `lifecycle` (not matching directory `sandbox`) avoids a
// collision with `internal/sandbox`'s own `package sandbox`. Most callers
// only need one or the other so import aliases stay rare.
package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// Row is the reconciler's view of a sandbox row. Mirrors the columns
// the state machine cares about. Other columns (config, image, name,
// created_at, etc.) are read-only here — they're set at insert time
// and never re-written by the reconciler.
type Row struct {
	ID                string         `db:"id"`
	TenantID          string         `db:"tenant_id"`
	SessionID         string         `db:"session_id"`
	Status            string         `db:"status"`
	LifecycleState    string         `db:"lifecycle_state"`
	DesiredState      string         `db:"desired_state"`
	ReconcileAfter    time.Time      `db:"reconcile_after"`
	ReconcileAttempts int            `db:"reconcile_attempts"`
	ReconcileLockedBy sql.NullString `db:"reconcile_locked_by"`
	ReconcileLockedAt sql.NullTime   `db:"reconcile_locked_at"`
	AgentTarget       sql.NullString `db:"agent_target"`
	ContainerID       sql.NullString `db:"container_id"`
	Error             sql.NullString `db:"error"`
	Backend           string         `db:"backend"`
	Name              string         `db:"name"`
	Image             string         `db:"image"`
	AgentID           sql.NullString `db:"agent_id"`
	Persistent        bool           `db:"persistent"`
	Config            []byte         `db:"config"` // serialized SandboxConfig JSON
	CreatedAt         time.Time      `db:"created_at"`
	UpdatedAt         time.Time      `db:"updated_at"`
}

// Repository is the only file in the new system that touches SQL.
// Keep it dumb — typed queries, no business logic. Lifecycle decisions
// belong in step(); orchestration belongs in Reconciler.
type Repository struct {
	db *sqlx.DB
}

// NewRepository binds a Repository to a database handle.
func NewRepository(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}

// ErrNotFound signals that a sandbox row doesn't exist (caller's choice
// whether to treat as 404 or InvalidArgument).
var ErrNotFound = errors.New("sandbox row not found")

// InsertPending writes a new pending row and returns it. Idempotent on
// id: if a row with the same id already exists in any non-terminal
// lifecycle state, returns that row unchanged (used for at-least-once
// delivery from FE retry storms).
func (r *Repository) InsertPending(ctx context.Context, row Row) (Row, error) {
	const insertQ = `
		INSERT INTO sandbox_instances (
			id, session_id, tenant_id, backend, image, status, config,
			lifecycle_state, desired_state, name, created_at, updated_at,
			reconcile_after, reconcile_attempts, persistent
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, NOW(), NOW(),
			NOW(), 0, $11
		)
		ON CONFLICT (id) DO NOTHING
		RETURNING id`

	var insertedID string
	err := r.db.QueryRowxContext(ctx, insertQ,
		row.ID, row.SessionID, row.TenantID, row.Backend, row.Image,
		row.Status, row.Config, row.LifecycleState, row.DesiredState,
		row.Name, row.Persistent,
	).Scan(&insertedID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Row{}, fmt.Errorf("InsertPending: insert: %w", err)
	}

	// Either we just inserted, or a row already exists. Read it back
	// so the caller gets the canonical state with NOTIFY fields, etc.
	return r.GetByID(ctx, row.ID)
}

// GetByID returns a row by id, or ErrNotFound.
func (r *Repository) GetByID(ctx context.Context, id string) (Row, error) {
	const q = selectColumns + ` WHERE id = $1`
	var row Row
	if err := r.db.GetContext(ctx, &row, q, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Row{}, ErrNotFound
		}
		return Row{}, fmt.Errorf("GetByID: %w", err)
	}
	return row, nil
}

// ClaimDue returns up to `limit` rows whose reconcile_after has passed
// and whose lifecycle_state is non-terminal. Rows are locked FOR UPDATE
// SKIP LOCKED so concurrent reconcilers (we leader-elect, but this is
// belt-and-suspenders) cannot double-claim.
//
// The transaction is owned by the caller; the rows are locked until tx
// is committed or rolled back. The caller MUST call ApplyTransition or
// RecordFailure on the same tx for each claimed row, then Commit.
func (r *Repository) ClaimDue(ctx context.Context, leaderID string, limit int) ([]Row, *sqlx.Tx, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("ClaimDue: begin: %w", err)
	}

	const claimQ = selectColumns + `
		WHERE reconcile_after <= NOW()
		  AND lifecycle_state IN ('pending', 'creating', 'stopping', 'reviving', 'terminating')
		ORDER BY reconcile_after ASC
		LIMIT $1
		FOR UPDATE SKIP LOCKED`

	var rows []Row
	if err := tx.SelectContext(ctx, &rows, claimQ, limit); err != nil {
		_ = tx.Rollback()
		return nil, nil, fmt.Errorf("ClaimDue: select: %w", err)
	}

	if len(rows) == 0 {
		_ = tx.Rollback()
		return nil, nil, nil
	}

	// Mark each claimed row as locked by us — defense in depth so an
	// orphaned tx (driver disconnected, etc.) leaves a fingerprint ops
	// can find via `WHERE reconcile_locked_at < NOW() - interval '5 min'`.
	const stampQ = `
		UPDATE sandbox_instances
		SET reconcile_locked_by = $1, reconcile_locked_at = NOW()
		WHERE id = ANY($2)`
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	if _, err := tx.ExecContext(ctx, stampQ, leaderID, pgArray(ids)); err != nil {
		_ = tx.Rollback()
		return nil, nil, fmt.Errorf("ClaimDue: stamp: %w", err)
	}

	return rows, tx, nil
}

// ApplyTransition writes the new state inside the open tx and commits.
// Resets reconcile_attempts on success and clears the lock fingerprint.
//
// When the row carries a non-empty agent_id, this also writes the
// matching agent_definitions.lifecycle_status in the same transaction.
// This implements the issue-9 invariant: agent lifecycle is a derived
// view of sandbox lifecycle, never a parallel state machine. The
// per-turn 'running' vs 'idle' distinction is orthogonal — turn-start
// / turn-end handlers flip a separate flag, and we preserve that
// flag's effect by leaving running rows in their existing agent state
// when the mapping resolves to idle.
//
// This is the ONLY path that should commit a claim tx in the success
// case. RecordFailure handles the error case.
func (r *Repository) ApplyTransition(ctx context.Context, tx *sqlx.Tx, next Row) error {
	const q = `
		UPDATE sandbox_instances
		SET lifecycle_state     = $2,
		    status              = $3,
		    desired_state       = $4,
		    container_id        = $5,
		    agent_target        = $6,
		    error               = $7,
		    reconcile_after     = $8,
		    reconcile_attempts  = 0,
		    reconcile_locked_by = NULL,
		    reconcile_locked_at = NULL,
		    updated_at          = NOW()
		WHERE id = $1`
	if _, err := tx.ExecContext(ctx, q,
		next.ID, next.LifecycleState, next.Status, next.DesiredState,
		next.ContainerID, next.AgentTarget, next.Error,
		next.ReconcileAfter,
	); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("ApplyTransition: %w", err)
	}

	// Issue-9: derive agent lifecycle from sandbox lifecycle. Best-
	// effort — failure here doesn't roll back the sandbox transition
	// (the agent row may not exist for non-trooper sandboxes, and we'd
	// rather have a slightly stale agent_definitions row than a wedged
	// reconciler). Logged but not surfaced.
	if next.AgentID.Valid && next.AgentID.String != "" {
		if err := r.applyAgentLifecycleInTx(ctx, tx, next.AgentID.String, next.LifecycleState); err != nil {
			// We could log here; keep the repo dependency-free and let
			// callers wrap with their own logger if needed.
			_ = err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("ApplyTransition: commit: %w", err)
	}
	return nil
}

// applyAgentLifecycleInTx writes the derived agent lifecycle_status
// inside the caller's tx. Reads has_active_turn off the agent row so
// running sandboxes correctly distinguish idle (no turn) from running
// (turn in flight). Skips the UPDATE when AgentLifecycleFor returns
// empty (unknown sandbox state).
//
// The agent_definitions.has_active_turn column is set/cleared by the
// agent runtime's turn-start and turn-end handlers; this function
// only reads it.
func (r *Repository) applyAgentLifecycleInTx(
	ctx context.Context,
	tx *sqlx.Tx,
	agentID, sandboxState string,
) error {
	// Read has_active_turn (default false if the column doesn't yet
	// exist on this DB — older schemas may not have it; treat as
	// 'no turn' so running sandbox → idle agent).
	var hasActiveTurn bool
	if err := tx.GetContext(ctx, &hasActiveTurn,
		`SELECT COALESCE(has_active_turn, false) FROM agent_definitions WHERE id = $1`,
		agentID); err != nil {
		// Agent row may not exist (non-trooper sandbox) or column may
		// be missing on a pre-issue-9 schema. Either way, fall back to
		// "no turn" and proceed; if the row truly doesn't exist the
		// UPDATE below will be a no-op.
		hasActiveTurn = false
	}

	desired := agentLifecycleForState(sandboxState, hasActiveTurn)
	if desired == "" {
		return nil
	}

	// Don't downgrade a 'running' agent to 'idle' just because the
	// reconciler tick saw the sandbox in StateRunning — that's the
	// turn-handler's job. We only flip if the sandbox state forces a
	// non-running mapping (provisioning, sleeping, terminated, etc.)
	// or if the agent is genuinely transitioning out of a stopped
	// state.
	const q = `
		UPDATE agent_definitions
		SET lifecycle_status = $2,
		    updated_at       = NOW()
		WHERE id = $1
		  AND lifecycle_status IS DISTINCT FROM $2
		  AND NOT (lifecycle_status = 'running' AND $2 = 'idle')`
	_, err := tx.ExecContext(ctx, q, agentID, desired)
	return err
}

// agentLifecycleForState wraps the package-level AgentLifecycleFor
// helper with the (state, hasActiveTurn) signature — kept package-
// private here so callers don't accidentally bypass the SQL guard
// above by writing the agent state directly.
func agentLifecycleForState(sandboxState string, hasActiveTurn bool) string {
	return AgentLifecycleFor(sandboxState, hasActiveTurn)
}

// RecordFailure increments attempts, sets reconcile_after with backoff,
// and transitions to terminal `failed` if the cap is hit. Commits the
// open tx.
//
// Backoff: min(15s, 2^attempts s). After maxAttempts (default 6) the
// row is parked in `failed` with the last error.
func (r *Repository) RecordFailure(
	ctx context.Context,
	tx *sqlx.Tx,
	row Row,
	cause error,
	maxAttempts int,
) error {
	nextAttempt := row.ReconcileAttempts + 1
	terminal := nextAttempt >= maxAttempts

	const q = `
		UPDATE sandbox_instances
		SET reconcile_attempts = $2,
		    reconcile_after    = $3,
		    lifecycle_state    = $4,
		    status             = $5,
		    error              = $6,
		    reconcile_locked_by = NULL,
		    reconcile_locked_at = NULL,
		    updated_at         = NOW()
		WHERE id = $1`

	state := row.LifecycleState
	status := row.Status
	if terminal {
		state = "failed"
		status = "failed"
	}

	if _, err := tx.ExecContext(ctx, q,
		row.ID,
		nextAttempt,
		nextBackoffAt(nextAttempt),
		state,
		status,
		cause.Error(),
	); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("RecordFailure: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("RecordFailure: commit: %w", err)
	}
	return nil
}

// SetDesiredState is the write API used by Stop / Revive / Terminate
// RPCs. Updates desired_state and pulls reconcile_after to NOW() so the
// next tick picks the row up immediately.
func (r *Repository) SetDesiredState(ctx context.Context, id, desired string) error {
	const q = `
		UPDATE sandbox_instances
		SET desired_state    = $2,
		    reconcile_after  = NOW(),
		    updated_at       = NOW()
		WHERE id = $1`
	res, err := r.db.ExecContext(ctx, q, id, desired)
	if err != nil {
		return fmt.Errorf("SetDesiredState: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListByTenant is the read API used by ListSandboxInstances. Pure SELECT,
// no merge with anything else.
func (r *Repository) ListByTenant(
	ctx context.Context,
	tenantID string,
	limit, offset int,
) ([]Row, int, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	const q = selectColumns + `
		WHERE tenant_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3`
	var rows []Row
	if err := r.db.SelectContext(ctx, &rows, q, tenantID, limit, offset); err != nil {
		return nil, 0, fmt.Errorf("ListByTenant: %w", err)
	}

	const countQ = `SELECT COUNT(*) FROM sandbox_instances WHERE tenant_id = $1`
	var total int
	if err := r.db.GetContext(ctx, &total, countQ, tenantID); err != nil {
		return rows, len(rows), fmt.Errorf("ListByTenant: count: %w", err)
	}
	return rows, total, nil
}

// nextBackoffAt computes the next reconcile_after for an attempt count.
// min(15s, 2^attempts s) — total budget after maxAttempts=6 is ~45s
// before terminal failed. Tight enough that users see failures fast,
// wide enough that transient blips don't burn the row.
func nextBackoffAt(attempts int) time.Time {
	secs := 1
	for i := 1; i < attempts; i++ {
		secs *= 2
		if secs >= 15 {
			secs = 15
			break
		}
	}
	return time.Now().Add(time.Duration(secs) * time.Second)
}

// pgArray adapts a Go []string into the lib/pq array type. Local
// shim to avoid leaking the lib/pq dep into callers.
func pgArray(s []string) interface{} {
	return stringArray(s)
}

type stringArray []string

func (s stringArray) Value() (any, error) {
	if s == nil {
		return nil, nil
	}
	// Postgres array literal: {"a","b","c"} with embedded quotes/backslashes escaped.
	out := make([]byte, 0, len(s)*8+2)
	out = append(out, '{')
	for i, v := range s {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, '"')
		for _, r := range v {
			if r == '"' || r == '\\' {
				out = append(out, '\\')
			}
			out = append(out, []byte(string(r))...)
		}
		out = append(out, '"')
	}
	out = append(out, '}')
	return string(out), nil
}

// selectColumns is the canonical projection for Row scans. Kept as a
// const so every read query stays in lockstep with the struct.
const selectColumns = `
	SELECT id, tenant_id, session_id, status, lifecycle_state,
	       COALESCE(desired_state, 'running') AS desired_state,
	       COALESCE(reconcile_after, NOW())   AS reconcile_after,
	       COALESCE(reconcile_attempts, 0)    AS reconcile_attempts,
	       reconcile_locked_by, reconcile_locked_at, agent_target,
	       container_id, error, COALESCE(backend, '') AS backend,
	       COALESCE(name, '') AS name, COALESCE(image, '') AS image,
	       agent_id, COALESCE(persistent, false) AS persistent,
	       COALESCE(config, '{}'::jsonb) AS config,
	       created_at, COALESCE(updated_at, created_at) AS updated_at
	FROM sandbox_instances`
