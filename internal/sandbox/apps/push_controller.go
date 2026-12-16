package apps

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/jmoiron/sqlx"
)

// Ephemeral checkout credentials never become part of the release spec.
// No authority is carried across a transaction, lease or retry.
type pushAttempt struct {
	head     *github.PushHead
	boot     string
	reason   pushReason
	attempt  int
	canAdopt bool
}

func (s *Service) processPush(parent context.Context, j job) {
	ctx, cancel := context.WithTimeout(parent, 6*time.Minute)
	defer cancel()
	if s.PushEnabled(j.Tenant) && !s.pushRetention(ctx, j.Tenant) {
		// No new persisted push data or guest work while retention is unknown.
		_ = yieldPushLease(ctx, s.DB, j)
		return
	}
	err := s.runPushAttempt(ctx, &j)
	if j.push.head != nil {
		j.push.head.Access.Close(ctx)
	}
	if err == nil || parent.Err() != nil {
		return
	}
	reason := reasonFor(err)
	if err = s.finishPush(parent, j, reason); err != nil {
		if !errors.Is(err, ErrChanged) {
			logError("push completion", reasonFor(err))
		}
		return
	}
	if reason == pushSuperseded && j.validPush() {
		s.WakePush(parent, j.Config.Push.Ref, "")
	}
}

func yieldPushLease(ctx context.Context, db sqlx.ExecerContext, j job) error {
	result, err := db.ExecContext(ctx, `UPDATE sandbox_apps SET lease=NULL,lease_until=NULL,next_check=now()+interval '1 minute'
 WHERE tenant_id=$1 AND label=$2 AND pending_release=$3 AND lease=$4 AND lease_until>clock_timestamp()
 AND sandbox_id=$5 AND active_release IS DISTINCT FROM $3`, j.Tenant, j.Label, j.Key, j.Lease, j.ID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrChanged
	}
	return nil
}

func (s *Service) runPushAttempt(ctx context.Context, j *job) error {
	if err := s.beginPushAttempt(ctx, j); err != nil {
		return err
	}
	if err := s.Runtime.RequireSandboxBilling(j.Tenant); err != nil {
		return err
	}
	if err := s.recordPhase(ctx, *j, "start"); err != nil {
		return err
	}
	if err := s.preparePushCheckout(ctx, j); err != nil {
		return err
	}
	if s.launch(ctx, j, j.ID) != "" {
		return j.push.reason
	}
	return s.promote(ctx, *j, j.push.boot)
}

// Lock the actual pending pointer even for a malformed marker. A failed or
// ambiguous commit must never allow cleanup of an active or reclaimed unit.
func lockPendingPush(ctx context.Context, tx *sqlx.Tx, j job) error {
	var held bool
	err := tx.GetContext(ctx, &held, `SELECT true FROM sandbox_apps a
 JOIN sandbox_app_releases r ON r.id=a.pending_release AND r.app_label=a.label
 WHERE a.tenant_id=$1 AND a.label=$2 AND a.sandbox_id=$3 AND a.pending_release=$4 AND a.lease=$5
 AND a.lease_until>clock_timestamp() AND a.active_release IS DISTINCT FROM $4
 AND r.state IN ('queued','building') AND r.spec ? 'push' FOR UPDATE OF a,r`,
		j.Tenant, j.Label, j.ID, j.Key, j.Lease)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrChanged
	}
	return err
}

func (s *Service) beginPushAttempt(ctx context.Context, j *job) error {
	if !j.validPush() {
		return pushRunMissing
	}
	if !s.PushEnabled(j.Tenant) {
		return pushDisabled
	}
	if !s.pushRetention(ctx, j.Tenant) {
		return pushPolicyUnavailable
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockPendingPush(ctx, tx, *j); err != nil {
		return err
	}
	if err = checkPushLease(ctx, tx, *j); err != nil {
		return err
	}
	m := *j.Config.Push
	run, err := loadPushRun(ctx, tx, m, true)
	if err != nil {
		return err
	}
	if run.State != "in_flight" || run.Release != j.Key {
		return pushRunMissing
	}
	if run.Expired || run.Attempts >= maxPushAttempts {
		return pushExhausted
	}
	if run.Reason == pushBilling && reasonFor(s.Runtime.RequireSandboxBilling(j.Tenant)) == pushBilling {
		return pushBilling
	}
	err = tx.GetContext(ctx, &j.push.attempt, `UPDATE hosting_push_runs SET attempts=attempts+1,reason='',
 retry_deadline=COALESCE(retry_deadline,now()+interval '30 minutes')
 WHERE tenant_id=$1 AND run_id=$2 AND release_id=$3 AND state='in_flight' RETURNING attempts`, j.Tenant, m.Run, j.Key)
	if err != nil {
		return err
	}
	e := pushEvent{pushMarker: m, Release: j.Key, Attempt: j.push.attempt, Transition: "attempt"}
	if err = e.append(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Use only the stored instance's exact binding. The webhook contributes
// neither the credentials nor the expected commit. No remote call holds a lock.
func (s *Service) candidateHead(ctx context.Context, j job) (github.PushHead, error) {
	if !j.validPush() {
		return github.PushHead{}, pushRunMissing
	}
	if !s.PushEnabled(j.Tenant) {
		return github.PushHead{}, pushDisabled
	}
	m := j.Config.Push
	run, err := loadPushRun(ctx, s.DB, *m, false)
	if err != nil {
		return github.PushHead{}, err
	}
	if run.Release != j.Key || run.State != "in_flight" {
		return github.PushHead{}, pushRunMissing
	}
	r, err := loadPushRule(ctx, s.DB, j.Tenant, j.Label, false)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && r.ID != m.Rule) {
		return github.PushHead{}, pushRunMissing
	}
	if err != nil {
		return github.PushHead{}, err
	}
	if !r.Enabled || r.Revision != m.Revision {
		return github.PushHead{}, pushApprovalRevoked
	}
	src, err := loadPushSource(ctx, s.DB, j.Tenant, r.Source, false)
	if err != nil {
		return github.PushHead{}, err
	}
	expected := r.marker(src)
	expected.SHA, expected.Run = run.SHA, run.ID
	if expected != *m {
		return github.PushHead{}, pushRunMissing
	}
	return s.openPush(ctx, src, nil)
}

func (s *Service) preparePushCheckout(parent context.Context, j *job) error {
	head, err := s.candidateHead(parent, *j)
	if err != nil {
		return err
	}
	j.push.head = &head
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	m := *j.Config.Push
	w, err := s.lockPushPhase(ctx, tx, m, j.Config, pushauth.Checkout, j, head.Access != nil)
	if err != nil {
		return err
	}
	if head.Missing {
		return pushSuperseded
	}
	if w.run.Attempts != j.push.attempt || j.push.attempt == 0 {
		return pushRunMissing
	}
	// Only a prior attempt which finished checkout and began readiness can
	// have left an adoptable service. A unit name alone is not sufficient.
	if err = tx.GetContext(ctx, &j.push.canAdopt, `SELECT r.commit_sha=$4 AND r.readiness_at IS NOT NULL AND COALESCE(r.spec->>'push_boot','')=$6
 FROM sandbox_apps a JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.pending_release
 WHERE a.tenant_id=$1 AND a.label=$2 AND r.id=$3 AND a.lease=$5`, j.Tenant, j.Label, j.Key, m.SHA, j.Lease, w.boot); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// A newer tip may already be waiting. This lease still owns exactly
	// its pinned candidate. Only promotion compares it with the desired tip.
	j.Commit, j.push.boot = m.SHA, w.boot
	return nil
}

// Persist the boot before starting a candidate. An interrupted worker may
// leave no run row, so the cleanup fence must survive independently of it.
func (s *Service) recordReadiness(ctx context.Context, j *job) error {
	if !j.Pending || j.Config.Push == nil {
		return s.recordPhase(ctx, *j, "readiness")
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE sandbox_app_releases r SET
 readiness_at=COALESCE(r.readiness_at,now()),spec=jsonb_set(r.spec,'{push_boot}',to_jsonb($6::text))
 FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.tenant_id=$1 AND a.label=$2 AND a.sandbox_id=$3 AND a.pending_release=$4 AND a.lease=$5
 AND a.lease_until>clock_timestamp() AND s.workspace_run_id=$6 AND `+live+`
 AND r.app_label=a.label AND r.id=a.pending_release AND r.state='building'
 AND r.spec ? 'push' AND r.commit_sha=$7`, j.Tenant, j.Label, j.ID, j.Key, j.Lease, j.push.boot, j.Config.Push.SHA)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrChanged
	}
	j.Config.PushBoot = j.push.boot
	return nil
}

func recordPushServed(ctx context.Context, tx *sqlx.Tx, j job) error {
	m := *j.Config.Push
	res, err := tx.ExecContext(ctx, `UPDATE hosting_push_runs SET state='served', reason=''
 WHERE tenant_id=$1 AND run_id=$2 AND rule_id=$3 AND rule_revision=$4 AND sha=$5
 AND release_id=$6 AND state='in_flight' AND attempts=$7`,
		m.Tenant, m.Run, m.Rule, m.Revision, m.SHA, j.Key, j.push.attempt)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return pushRunMissing
	}
	e := pushEvent{pushMarker: m, Transition: "served", Release: j.Key, Attempt: j.push.attempt}
	if err = e.append(ctx, tx); err != nil {
		return err
	}
	res, err = tx.ExecContext(ctx, `UPDATE sandbox_apps SET lease=NULL,lease_until=NULL,next_check=now()+interval '10 seconds'
 WHERE tenant_id=$1 AND label=$2 AND sandbox_id=$3 AND active_release=$4 AND pending_release IS NULL
 AND lease=$5 AND lease_until>clock_timestamp()`, j.Tenant, j.Label, j.ID, j.Key, j.Lease)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrChanged
	}
	return nil
}
