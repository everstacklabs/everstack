package apps

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// Read the append-only admission record, independent of either mutable FK.
// Even a malformed marker cannot supply someone else's audit scope.
func pendingEvent(ctx context.Context, tx *sqlx.Tx, j job) (pushEvent, error) {
	e := pushEvent{Release: j.Key}
	err := tx.QueryRowxContext(ctx, `SELECT tenant_id,project_id,environment_id,placement_id,sandbox_id,incarnation,app_label,
 approver_id,source_id,branch,repository_id,rule_id,rule_revision,run_id,sha FROM hosting_push_events
 WHERE tenant_id=$1 AND app_label=$2 AND sandbox_id=$3 AND release_id=$4 AND transition='admitted'
 ORDER BY occurred_at DESC LIMIT 1`, j.Tenant, j.Label, j.ID, j.Key).Scan(&e.Tenant, &e.Project, &e.Environment, &e.Placement, &e.Origin,
		&e.Incarnation, &e.Label, &e.Approver, &e.Source, &e.Ref.Branch, &e.Ref.RepositoryID, &e.Rule, &e.Revision, &e.Run, &e.SHA)
	return e, err
}

func (s *Service) finishPush(parent context.Context, j job, reason pushReason) error {
	started := time.Now()
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	hold := s.PushEnabled(j.Tenant) && !s.pushRetention(ctx, j.Tenant)
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockPendingPush(ctx, tx, j); err != nil {
		return err
	}
	e, err := pendingEvent(ctx, tx, j)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var run pushRun
	if err == nil {
		run, err = loadPushRun(ctx, tx, e.pushMarker, true)
		if err != nil && !errors.Is(err, pushRunMissing) {
			return err
		}
	}
	if err != nil || run.State != "in_flight" || run.Release != j.Key || !j.validPush() {
		reason = pushRunMissing
	}
	if (reason.temporary() || reason == pushBilling) && (run.Attempts >= maxPushAttempts || run.Expired) {
		reason = pushExhausted
	}
	state, delay := "failed", 10*time.Second
	e.Reason, e.Attempt, e.Transition = reason, run.Attempts, "failed"
	switch {
	case reason == pushBilling:
		state, e.Transition, delay = "in_flight", "blocked", time.Minute
	case reason.temporary():
		state, e.Transition, delay = "in_flight", "retry", nextPushDelay(run.Attempts)
	case reason == pushSuperseded:
		state, e.Transition = "superseded", "superseded"
	}
	retry := state == "in_flight"
	// Only the owner of an unexpired pending pointer can stop an unserved
	// unit. A reclaimed worker cannot stop even the same release's next try.
	var protected bool
	if e.Incarnation != "" {
		err = tx.GetContext(ctx, &protected, `SELECT COALESCE(r.spec->>'variable_version','')<>''
 FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.pending_release
 WHERE a.tenant_id=$1 AND a.label=$2 AND a.sandbox_id=$3 AND a.pending_release=$4 AND a.lease=$5
 AND a.lease_until>clock_timestamp() AND a.incarnation=$6 AND r.commit_sha=$7 AND r.readiness_at IS NOT NULL
 AND s.workspace_run_id<>'' AND s.workspace_run_id=r.spec->>'push_boot' AND `+live+` FOR SHARE OF s`,
			j.Tenant, j.Label, j.ID, j.Key, j.Lease, e.Incarnation, e.SHA)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && protected {
			// A crashed attempt may have recorded its previous lease. The app
			// lock above proves this worker now owns the same pending release.
			_, err = tx.ExecContext(ctx, `UPDATE sandbox_app_runtime_units SET cleanup=true,next_check=now()
 WHERE tenant_id=$1 AND app_label=$2 AND sandbox_id=$3 AND release_id=$4 AND incarnation=$5`,
				j.Tenant, j.Label, j.ID, j.Key, e.Incarnation)
			if err != nil {
				return err
			}
		} else if err == nil {
			s.stopUnit(ctx, j.ID, j.Key)
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sandbox_app_link_targets
 WHERE tenant_id=$1 AND app_label=$2 AND sandbox_id=$3 AND release_id=$4`,
		j.Tenant, j.Label, j.ID, j.Key); err != nil {
		return err
	}
	// A retention change during the build still requires cleanup. Yield
	// only the lease. Never write a new outcome or advance this run.
	if hold {
		if err = yieldPushLease(ctx, tx, j); err != nil {
			return err
		}
		return tx.Commit()
	}
	if run.ID != "" && run.State == "in_flight" && (run.Release == j.Key || run.Release == "") {
		if _, err = tx.ExecContext(ctx, `UPDATE hosting_push_runs SET state=$3, reason=$4,
 next_attempt_at=now()+$5*interval '1 millisecond'
 WHERE tenant_id=$1 AND run_id=$2 AND (release_id=$6 OR release_id IS NULL) AND state='in_flight'`,
			j.Tenant, run.ID, state, reason, delay.Milliseconds(), j.Key); err != nil {
			return err
		}
	}
	if e.Rule != "" && !(reason == pushBilling && run.Reason == pushBilling) {
		if err = e.append(ctx, tx); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE sandbox_app_releases r SET
 state=CASE WHEN $4 THEN 'queued' ELSE 'failed' END,detail=$5,finished_at=CASE WHEN NOT $4 THEN now() END
 FROM sandbox_apps a WHERE a.tenant_id=$1 AND a.label=$2 AND a.pending_release=$3
 AND r.id=a.pending_release AND r.app_label=a.label AND a.lease=$6`,
		j.Tenant, j.Label, j.Key, retry, reason.detail(), j.Lease); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE sandbox_apps SET lease=NULL,lease_until=NULL,
 next_check=now()+$6*interval '1 millisecond',pending_release=CASE WHEN $7 THEN pending_release END
 WHERE tenant_id=$1 AND label=$2 AND sandbox_id=$3 AND pending_release=$4 AND lease=$5 AND lease_until>clock_timestamp()
 AND active_release IS DISTINCT FROM $4`, j.Tenant, j.Label, j.ID, j.Key, j.Lease, delay.Milliseconds(), retry)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrChanged
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if !retry {
		result := "failed"
		switch reason {
		case pushSuperseded, pushApprovalRevoked, pushDisabled, pushDeleted:
			result = "canceled"
		}
		event := j.releaseEvent()
		event.Placement = e.Placement
		s.observeFinished(ctx, event, result)
	}
	if protected {
		s.reapUnits(ctx, j.Label, j.Key)
	}
	switch reason {
	case pushCheckoutFailed, pushSHAMismatch, pushBuildFailed, pushStartFailed, pushUnhealthy, pushExhausted:
		s.Projects.ReleaseFailed(ctx, j.Tenant, j.Label, j.Key, started)
	}
	return nil
}

func (r pushReason) detail() string {
	switch r {
	case pushBusy:
		return "Waiting for a checkout slot."
	case pushPaused:
		return "Compute is paused."
	case pushBilling:
		return "Compute billing is required."
	case pushPortBusy:
		return "The approved port is busy."
	case pushGitHubUnavailable:
		return "GitHub is temporarily unavailable."
	case pushPolicyUnavailable:
		return "Could not verify deployment access."
	case pushPrivateDenied:
		return "The plan does not allow private repositories."
	case pushBindingChanged:
		return "Review the GitHub installation and repository."
	case pushDrift:
		return "Review the updated app settings."
	case pushSuperseded:
		return "The approved branch changed before promotion."
	case pushApprovalRevoked, pushDisabled:
		return "Automatic deployment is disabled."
	case pushSHAMismatch:
		return "Checkout returned an unexpected commit."
	case pushCheckoutFailed:
		return "Git checkout failed."
	case pushBuildFailed:
		return "Build failed. Check the build logs."
	case pushStartFailed:
		return "Could not start the app."
	case pushUnhealthy:
		return "The new release failed its health check."
	case pushExhausted:
		return "The automatic deployment reached its retry limit."
	default:
		return "The approved deployment run is missing."
	}
}
