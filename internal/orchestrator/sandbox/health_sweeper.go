package lifecycle

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
	"golang.org/x/sync/errgroup"
)

// HealthSweeper detects VMs that died outside the system's control
// (guest crash, OOM kill, fcagent host loss) and surfaces them as the
// recoverable 'error' state instead of leaving the row 'running'
// forever.
//
// Before this existed, a dead VM was invisible: the DB said running,
// the admin UI offered a shell that could never connect, and nothing
// converged until a user manually terminated. The fcagent-side health
// monitor flips its OWN state, but no component mapped that onto the
// lifecycle row.
//
// Detection is poll-based: every Interval the sweeper asks the
// executor's BackendStatus for each running row. A typed NotFound (or
// route-missing-with-VM-not-found) answer is recorded as a suspect; a
// CONFIRMING second miss at least ConfirmAfter later flips the row to
// error with error_reason='vm_not_found'. The two-strike rule avoids
// flapping during fcagent rolling restarts where Status briefly errors
// for healthy VMs.
//
// Transport errors (agent unreachable, DNS blip) are NOT suspects;
// only authoritative "I do not have this VM" answers count.
type HealthSweeper struct {
	db       *sqlx.DB
	repo     *Repository
	executor Executor

	leaderKey string

	Interval     time.Duration
	ConfirmAfter time.Duration
	BatchLimit   int
}

// missingComputeCloser is optionally implemented by the production executor.
// A confirmed-missing VM has stopped consuming compute even though its DB row
// still says running, so the open billing window must be closed before the row
// moves to error. Keeping this optional avoids coupling pure lifecycle tests to
// billing internals.
type missingComputeCloser interface {
	CloseMissingCompute(ctx context.Context, id, reason string, expectedStart, endedAt time.Time) error
}

// NewHealthSweeper returns a sweeper with production defaults.
//
// Each batch visits the least recently checked runs. A complete pass takes
// ceil(running / BatchLimit) ticks when probe latency fits the interval.
func NewHealthSweeper(db *sqlx.DB, repo *Repository, executor Executor) *HealthSweeper {
	return &HealthSweeper{
		db:           db,
		repo:         repo,
		executor:     executor,
		leaderKey:    "sandbox-health-sweeper",
		Interval:     30 * time.Second,
		ConfirmAfter: 20 * time.Second,
		BatchLimit:   200,
	}
}

// Run blocks until ctx is cancelled.
func (h *HealthSweeper) Run(ctx context.Context) error {
	logger.WithFields(
		"interval_s", h.Interval.Seconds(),
		"confirm_after_s", h.ConfirmAfter.Seconds(),
	).Info("sandbox_health_sweeper: starting")

	t := time.NewTicker(h.Interval)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("sandbox_health_sweeper: stopping")
			return ctx.Err()
		case <-t.C:
			h.tick(ctx)
		}
	}
}

func (h *HealthSweeper) tick(ctx context.Context) {
	tx, err := h.db.BeginTxx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	var locked bool
	if err := tx.GetContext(ctx, &locked,
		`SELECT pg_try_advisory_xact_lock(hashtext($1))`, h.leaderKey); err != nil || !locked {
		return
	}

	const q = `
		SELECT s.id, s.backend, s.create_runner AS node, COALESCE(s.agent_target,'') AS owner,
		       s.workspace_run_id AS run_id, s.billing_started_at, h.missing_since
		FROM sandbox_instances s
		LEFT JOIN sandbox_health_observations h
		  ON h.sandbox_id = s.id AND h.run_id = s.workspace_run_id
		WHERE s.lifecycle_state = 'running' AND s.desired_state = 'running'
		ORDER BY COALESCE(h.checked_at, s.created_at), s.id
		LIMIT $1`
	type runningRow struct {
		ID           string
		Backend      string
		Node         string
		Owner        string
		RunID        string       `db:"run_id"`
		Started      sql.NullTime `db:"billing_started_at"`
		MissingSince sql.NullTime `db:"missing_since"`
	}
	var rows []runningRow
	if err := tx.SelectContext(ctx, &rows, q, h.BatchLimit); err != nil {
		logger.WithFields("error", err.Error()).
			Warn("sandbox_health_sweeper: query failed")
		return
	}

	// Bound fan-out so one disconnected runner cannot stall every probe in
	// the batch. Only the leader writes observations, after the probes finish.
	type observation struct {
		missing bool
		at      time.Time
	}
	results := make([]observation, len(rows))
	backend, hasBackendName := h.executor.(interface{ BackendName() string })
	remoteGateway := hasBackendName && backend.BackendName() == "firecracker-agent"
	var probes errgroup.Group
	probes.SetLimit(8)
	for i, row := range rows {
		probes.Go(func() error {
			probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			var missing bool
			if remoteGateway || row.Backend == "firecracker-agent" {
				if remote, ok := h.executor.(interface {
					RemoteSandboxMissing(context.Context, string, string, string) bool
				}); ok {
					missing = remote.RemoteSandboxMissing(probeCtx, row.ID, row.Owner, row.Node)
				}
			} else {
				_, err := h.executor.BackendStatus(probeCtx, row.ID)
				// Local backends explicitly distinguish a missing allocation from
				// transport, DNS and routing failures (which can also say "not found").
				var absent *sandbox.SandboxAbsentError
				missing = errors.As(err, &absent)
			}
			results[i] = observation{missing, time.Now().UTC()}
			return nil
		})
	}
	_ = probes.Wait()
	if ctx.Err() != nil {
		return
	}
	for i, row := range rows {
		missing, now := results[i].missing, results[i].at
		var first sql.NullTime
		if missing {
			first = row.MissingSince
			if !first.Valid {
				first = sql.NullTime{Time: now, Valid: true}
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO sandbox_health_observations(sandbox_id, run_id, checked_at, missing_since)
			SELECT id, workspace_run_id, $3, $4 FROM sandbox_instances
			WHERE id=$1 AND workspace_run_id=$2 AND lifecycle_state='running' AND desired_state='running'
			ON CONFLICT(sandbox_id) DO UPDATE SET run_id=EXCLUDED.run_id, checked_at=EXCLUDED.checked_at, missing_since=EXCLUDED.missing_since`, row.ID, row.RunID, now, first)
		if err != nil {
			logger.WithFields("error", err.Error()).Warn("sandbox health observation failed")
			return
		}
		if !missing || !row.MissingSince.Valid || now.Sub(row.MissingSince.Time) < h.ConfirmAfter {
			continue
		}
		if row.Started.Valid {
			closer, ok := h.executor.(missingComputeCloser)
			if !ok || row.MissingSince.Time.Before(row.Started.Time) {
				continue
			}
			// Confirmation guards the lifecycle transition. The first consecutive
			// absence bounds the charge, even if a full fleet scan takes minutes.
			if err := closer.CloseMissingCompute(ctx, row.ID, "vm_not_found", row.Started.Time, row.MissingSince.Time); err != nil {
				logger.WithFields("sandbox_id", row.ID, "error", err.Error()).Warn("sandbox health check could not close compute window")
				continue
			}
		}
		if err := h.repo.MarkError(ctx, row.ID, "vm_not_found", row.RunID); err != nil {
			logger.WithFields("sandbox_id", row.ID, "error", err.Error()).Warn("sandbox health check could not mark missing run")
		}
	}
	if err := tx.Commit(); err != nil {
		logger.WithFields("error", err.Error()).Warn("sandbox health observations commit failed")
	}
}
