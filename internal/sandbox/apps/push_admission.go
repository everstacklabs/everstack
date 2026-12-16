package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const maxPushAttempts = 5

type pushRun struct {
	ID, Rule, SHA, State, Release, Active string
	Reason                                pushReason
	Revision                              int64
	Attempts                              int
	Expired                               bool
}

const runColumns = `run_id AS id,rule_id AS rule,rule_revision AS revision,sha,state,reason,
 COALESCE(release_id,'') AS release,expected_active_id AS active,attempts,
 COALESCE(retry_deadline<=clock_timestamp(),false) AS expired`

func loadPushRun(ctx context.Context, q sqlx.QueryerContext, m pushMarker, lock bool) (pushRun, error) {
	query := "SELECT " + runColumns + " FROM hosting_push_runs WHERE tenant_id=$1 AND rule_id=$2 AND run_id=$3 AND rule_revision=$4"
	if lock {
		query += " FOR UPDATE"
	}
	var run pushRun
	err := sqlx.GetContext(ctx, q, &run, query, m.Tenant, m.Rule, m.Run, m.Revision)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && m.SHA != "" && m.SHA != run.SHA) {
		return run, pushRunMissing
	}
	return run, err
}

func nextPushDelay(attempt int) time.Duration {
	base := 15 * time.Second << min(5, max(0, attempt-1))
	return min(5*time.Minute, base+rand.N(base/4))
}

type lockedPush struct {
	app   pushApp
	rule  pushRule
	src   pushSource
	run   pushRun
	boot  string
	proof *pushauth.PushAuthority
}

// Lock order: deployment group, ordered machines, app, source, rule, run.
// The caller supplies a phase-scoped context and cancels it before returning.
// A confirmed loss is the only refusal that commits this transaction.
func (s *Service) lockPushPhase(ctx context.Context, tx *sqlx.Tx, m pushMarker, cfg spec, phase pushauth.Phase, j *job, authenticated bool) (lockedPush, error) {
	var w lockedPush
	if !s.PushEnabled(m.Tenant) {
		return w, pushDisabled
	}
	if len(cfg.Machines) == 0 || cfg.Worker || cfg.Machines[0] != (machine{ID: m.Origin, Incarnation: m.Incarnation}) {
		return w, pushRunMissing
	}
	machines := make(map[string]string, len(cfg.Machines))
	ids := make([]string, 0, len(cfg.Machines))
	for _, machine := range cfg.Machines {
		if machine.ID == "" || machine.Incarnation == "" || machines[machine.ID] != "" {
			return w, pushRunMissing
		}
		machines[machine.ID] = machine.Incarnation
		ids = append(ids, machine.ID)
	}
	if err := s.Projects.LockPushPool(ctx, tx, m.Tenant, ids); err != nil {
		return w, err
	}
	a, err := loadPushApp(ctx, tx, m.Tenant, m.Origin, true)
	if errors.Is(err, projects.ErrNotFound) {
		return w, pushRunMissing
	}
	if err != nil {
		return w, err
	}
	if a.Placement != m.Placement || a.Label != m.Label || a.Incarnation != m.Incarnation ||
		!slices.Equal(a.Config.Machines, cfg.Machines) {
		return w, pushDrift
	}
	if phase == pushauth.Admission {
		if a.Pending != "" {
			return w, ErrBusy
		}
	} else {
		if j == nil || !j.validPush() || a.Pending != j.Key {
			return w, pushRunMissing
		}
		if err = checkPushLease(ctx, tx, *j); err != nil {
			return w, err
		}
	}
	r, src, err := lockPushRule(ctx, tx, m.Tenant, m.Label)
	if err != nil {
		return w, err
	}
	run, err := loadPushRun(ctx, tx, m, true)
	if err != nil {
		return w, err
	}
	if phase == pushauth.Admission {
		if run.State != "waiting" || run.Release != "" || r.Desired != run.ID {
			return w, ErrBusy
		}
	} else if run.State != "in_flight" || run.Release != j.Key {
		return w, pushRunMissing
	}
	if !r.Enabled || r.Revision != m.Revision {
		return w, pushApprovalRevoked
	}
	expected := r.marker(src)
	expected.SHA, expected.Run = run.SHA, run.ID
	if expected != m {
		return w, pushRunMissing
	}
	if !r.matchesSettings(a) || !r.matchesSource(a, src) || run.Active != a.Active {
		return w, pushDrift
	}
	if phase != pushauth.Admission && (len(cfg.Requires) != 0 || cfg.Port != r.nextPort(a.Port) || cfg.VariableVersion != a.Config.VariableVersion ||
		cfg.Linked != a.Config.Linked || cfg.InstallationID != src.Installation ||
		pushDigest(cfg, true, a.Version, a.Services) != r.Digest) {
		return w, pushDrift
	}
	q, err := s.pushPolicy(ctx, m.Tenant)
	if err != nil || q.Organization != src.Organization {
		return w, pushPolicyUnavailable
	}
	if authenticated && !q.PrivateAllowed {
		return w, pushPrivateDenied
	}
	proof, v := pushauth.ForRelease(ctx, s.Projects.Accounts, r.approval(src), pushauth.Release{
		Rule: m.Rule, Revision: m.Revision, Run: m.Run, Placement: m.Placement, Phase: phase,
		Label: m.Label, Origin: m.Origin, Machines: machines, Services: r.Services, Version: r.Version, Port: r.nextPort(a.Port),
	})
	if v == pushauth.Revoke {
		if err = disablePush(ctx, tx, r, src, "policy", pushApprovalRevoked); err != nil {
			return w, err
		}
		if err = tx.Commit(); err != nil {
			return w, err
		}
		return w, pushApprovalRevoked
	}
	if v != pushauth.Permit {
		return w, pushPolicyUnavailable
	}
	if phase == pushauth.Promotion && (r.Desired != m.Run || r.Tip.String != m.SHA) {
		return w, pushSuperseded
	}
	if run.Expired {
		return w, pushExhausted
	}
	publish := &projects.Publish{Pool: cfg.Pool, Port: r.nextPort(a.Port)}
	if err = s.Projects.CheckPushWrite(ctx, tx, m.Tenant, m.Origin, m.Placement, publish, proof); err != nil {
		return w, err
	}
	for i, target := range cfg.Machines {
		if !sandbox.CanAccessPushMachine(proof, m.Tenant, target.ID, target.Incarnation) ||
			!sandbox.PushAutomationAllowed(proof, m.Tenant, m.Rule, m.Revision, m.Run, phase, target.ID, target.Incarnation) {
			return w, pushDrift
		}
		var boot, backend string
		err = tx.QueryRowxContext(ctx, `SELECT s.workspace_run_id,s.backend FROM sandbox_instances s
 WHERE `+owner+`=$1 AND s.id=$2 AND s.workspace_incarnation=$3 AND s.destroyed_at IS NULL
 AND COALESCE(s.config->>'network_mode','') IN ('','allow','whitelist')
 AND (($4 AND `+live+`) OR (NOT $4 AND s.lifecycle_state IN ('running','sleeping') AND NOT s.persistent AND s.agent_id IS NULL))`,
			m.Tenant, target.ID, target.Incarnation, i == 0).Scan(&boot, &backend)
		if err != nil || !sandbox.SupportsGuestGitCheckout(backend) {
			return w, pushPolicyUnavailable
		}
		if i == 0 {
			w.boot = boot
		}
	}
	if w.boot == "" {
		return w, pushPolicyUnavailable
	}
	if phase != pushauth.Admission {
		// The saved environment may only be consumed at the approved version.
		// Reuse both nested database use checks without permitting edits.
		var patch *VariablePatch
		if a.Version != "" {
			patch = &VariablePatch{Version: a.Version}
		}
		if err = s.stageReleaseEnvironment(ctx, tx, m.Tenant, m.Label, patch, &cfg, false, proof); err != nil {
			return w, err
		}
		if cfg.VariableVersion != a.Config.VariableVersion || cfg.Linked != a.Config.Linked {
			return w, pushDrift
		}
	}
	w.app, w.src, w.rule, w.run, w.proof = a, src, r, run, proof
	return w, nil
}

// Check the stored marker too. Neither a missing run nor a mismatched job
// object may be treated as approval for a manual release.
func checkPushLease(ctx context.Context, tx *sqlx.Tx, j job) error {
	var raw []byte
	err := tx.GetContext(ctx, &raw, `SELECT r.spec FROM sandbox_apps a JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=a.pending_release
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND a.label=$3 AND a.pending_release=$4 AND a.lease=$5
 AND a.lease_until>clock_timestamp() AND r.state IN ('queued','building') FOR UPDATE OF r`, j.Tenant, j.ID, j.Label, j.Key, j.Lease)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrChanged
	}
	if err != nil {
		return err
	}
	var stored spec
	if json.Unmarshal(raw, &stored) != nil || stored.Push == nil || !reflect.DeepEqual(stored, j.Config) ||
		stored.Ref != stored.Push.SHA {
		return pushRunMissing
	}
	return nil
}

func (j job) validPush() bool {
	m := j.Config.Push
	return j.Pending && m != nil && m.Tenant == j.Tenant && m.Label == j.Label && m.Origin == j.ID &&
		uuid.Validate(m.Rule) == nil && uuid.Validate(m.Run) == nil && uuid.Validate(m.Source) == nil && uuid.Validate(m.Placement) == nil &&
		m.Revision > 0 && !j.Config.Worker && len(j.Config.Machines) > 0 &&
		m.Incarnation == j.Config.Machines[0].Incarnation && j.Config.Machines[0].ID == j.ID &&
		commitPattern.MatchString(m.SHA) && j.Config.Ref == m.SHA && (j.Commit == "" || j.Commit == m.SHA)
}

// The leader only reads eligible waiting work. No release or retry budget is
// spent waiting behind a manual build, a competing controller or a prior tip.
func (s *Service) admitNextPush(ctx context.Context, db pushSession, tenant string) error {
	if !s.pushRetention(ctx, tenant) {
		return sql.ErrNoRows
	}
	var label string
	err := s.DB.GetContext(ctx, &label, `SELECT r.app_label FROM hosting_push_rules r
 JOIN hosting_push_runs u ON u.tenant_id=$1 AND u.rule_id=r.rule_id AND u.rule_revision=r.revision AND u.run_id=r.desired_run_id
 JOIN sandbox_apps a ON a.tenant_id=$1 AND a.label=r.app_label AND a.sandbox_id=r.sandbox_id AND a.incarnation=r.incarnation
 WHERE r.tenant_id=$1 AND r.enabled AND r.blocked_reason='' AND u.state='waiting' AND u.next_attempt_at<=now()
 AND a.published AND a.pending_release IS NULL AND NOT EXISTS(SELECT 1 FROM hosting_push_runs b
 WHERE b.tenant_id=$1 AND b.rule_id=r.rule_id AND b.state='in_flight') ORDER BY u.next_attempt_at,u.run_id LIMIT 1`, tenant)
	if err != nil {
		return err
	}
	r, err := loadPushRule(ctx, s.DB, tenant, label, false)
	if err != nil {
		return err
	}
	if !r.Enabled || r.Desired == "" {
		return sql.ErrNoRows
	}
	src, err := loadPushSource(ctx, s.DB, tenant, r.Source, false)
	if err != nil {
		return err
	}
	m := r.marker(src)
	m.Run, m.SHA = r.Desired, r.Tip.String
	err = s.admitPush(ctx, db, src, m)
	if err == nil || errors.Is(err, ErrBusy) || errors.Is(err, pushApprovalRevoked) || errors.Is(err, pushRunMissing) {
		return nil
	}
	return s.deferPushAdmission(ctx, db, m, reasonFor(err))
}

func (s *Service) admitPush(ctx context.Context, db pushSession, src pushSource, m pushMarker) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	before, err := loadPushApp(ctx, s.DB, m.Tenant, m.Origin, false)
	if err != nil {
		return err
	}
	if before.Pending != "" {
		return ErrBusy
	}
	head, err := s.openPush(ctx, src, &before)
	if err != nil {
		return err
	}
	head.Access.Close(ctx)
	if head.Missing || head.SHA != m.SHA {
		s.WakePush(ctx, m.Ref, "")
		return ErrBusy
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	w, err := s.lockPushPhase(ctx, tx, m, before.Config, pushauth.Admission, nil, head.Access != nil)
	if err != nil {
		return err
	}
	if w.run.Attempts >= maxPushAttempts {
		return pushExhausted
	}
	if before.Active != w.app.Active || before.Commit != w.app.Commit {
		return ErrBusy
	}
	a := w.app
	port := w.rule.nextPort(a.Port)
	if err = s.Runtime.RequireSandboxBilling(m.Tenant); err != nil {
		return err
	}
	if err = s.checkReleasePort(ctx, m.Origin, port); err != nil {
		return err
	}
	source := a.Config.Source
	source.Ref, source.Repo, source.InstallationID = m.SHA, head.FullName, src.Installation
	var patch *VariablePatch
	if a.Version != "" {
		if !s.CanManagePushVariables(w.proof, m.Tenant, m.Label, a.Version) {
			return pushDrift
		}
		if _, err = s.reviewedEnvironment(ctx, tx, a); err != nil {
			return err
		}
		patch = &VariablePatch{Version: a.Version}
	}
	key := uuid.NewString()
	q := releaseSubmission{tenant: m.Tenant, origin: m.Origin, incarnation: m.Incarnation, boot: w.boot, key: key, actor: "github_push", push: &m, linked: a.Config.Linked,
		deployment: &Deployment{Port: port, Label: m.Label, Revision: a.Revision, HealthPath: a.Config.Health, Published: true, KeepRunning: true},
		request:    Request{Source: &source, expectedActive: a.Active, CreatedBy: "github_push", Variables: patch}}
	if err = s.queueRelease(ctx, tx, &q, w.proof); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE hosting_push_runs SET state='in_flight',release_id=$3,reason=''
 WHERE tenant_id=$1 AND run_id=$2 AND state='waiting' AND release_id IS NULL`, m.Tenant, m.Run, key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrBusy
	}
	e := pushEvent{pushMarker: m, Transition: "admitted", Release: key, Trigger: "reconciler"}
	if err = e.append(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.observeQueued(ctx, q.event)
	return nil
}

// An unadmitted failure has no release row. Preserve a single retry budget
// when the same run later reaches the controller.
func (s *Service) deferPushAdmission(ctx context.Context, db pushSession, m pushMarker, reason pushReason) error {
	if !s.pushRetention(ctx, m.Tenant) {
		return ErrPushUnavailable
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	run, err := loadPushRun(ctx, tx, m, true)
	if err != nil {
		return err
	}
	if run.State != "waiting" {
		return nil
	}
	if reason == pushBilling {
		// Billing is a prerequisite. Checking it again does not constitute
		// another checkout attempt or refresh an existing deadline.
		_, err = tx.ExecContext(ctx, `UPDATE hosting_push_runs SET reason=$3,next_attempt_at=now()+interval '1 minute'
 WHERE tenant_id=$1 AND run_id=$2 AND state='waiting'`, m.Tenant, m.Run, reason)
		if err != nil {
			return err
		}
		if run.Reason != reason {
			e := pushEvent{pushMarker: m, Attempt: run.Attempts, Reason: reason, Transition: "blocked", Trigger: "reconciler"}
			if err = e.append(ctx, tx); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	attempt := min(maxPushAttempts, run.Attempts+1)
	state, transition := "waiting", "retry"
	if reason.temporary() && (attempt >= maxPushAttempts || run.Expired) {
		reason = pushExhausted
	}
	if !reason.temporary() {
		state, transition = "failed", "failed"
	}
	_, err = tx.ExecContext(ctx, `UPDATE hosting_push_runs SET state=$3,reason=$4,attempts=$5,
 retry_deadline=COALESCE(retry_deadline,now()+interval '30 minutes'),next_attempt_at=now()+$6*interval '1 millisecond'
 WHERE tenant_id=$1 AND run_id=$2 AND state='waiting'`, m.Tenant, m.Run, state, reason, attempt, nextPushDelay(attempt).Milliseconds())
	if err != nil {
		return err
	}
	e := pushEvent{pushMarker: m, Attempt: attempt, Reason: reason, Transition: transition, Trigger: "reconciler"}
	if err = e.append(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}
