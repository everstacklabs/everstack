package apps

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/jmoiron/sqlx"
)

const pushLeaderLock = "hosting-push-deploys-v1"

// Both writes of a check run on the elected connection. Losing the session
// while waiting on GitHub discards the response along with the advisory lock.
type pushSession interface {
	BeginTxx(context.Context, *sql.TxOptions) (*sqlx.Tx, error)
}

type pushCheck struct {
	src   pushSource
	rules []pushRule
}

func (s *Service) duePush(ctx context.Context, db pushSession, tenant string) (pushCheck, error) {
	var check pushCheck
	if !s.pushRetention(ctx, tenant) {
		return check, sql.ErrNoRows
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return check, err
	}
	defer tx.Rollback()
	err = tx.GetContext(ctx, &check.src, `SELECT `+sourceColumns+` FROM hosting_push_sources
 WHERE tenant_id=$1 AND next_check_at<=now() ORDER BY next_check_at,source_id LIMIT 1 FOR UPDATE SKIP LOCKED`, tenant)
	if err != nil {
		return check, err
	}
	src := &check.src
	if err = tx.SelectContext(ctx, &check.rules, `SELECT `+ruleColumns+` FROM hosting_push_rules
 WHERE tenant_id=$1 AND source_id=$2 AND enabled ORDER BY rule_id`, tenant, src.ID); err != nil {
		return check, err
	}
	if len(check.rules) == 0 {
		// Placements can disappear through cascades without an explicit disable.
		if err = detachPushSource(ctx, tx, tenant, src.ID); err != nil {
			return check, err
		}
		return check, tx.Commit()
	}
	err = tx.GetContext(ctx, &src.Checked, `UPDATE hosting_push_sources SET last_check_at=clock_timestamp(),
 next_check_at=now()+interval '1 minute',delivery_id=NULL WHERE tenant_id=$1 AND source_id=$2 RETURNING last_check_at`, tenant, src.ID)
	if err != nil {
		return check, err
	}
	return check, tx.Commit()
}

// Reconcile only a binding that still belongs to this managed instance.
// A policy refusal is actionable even during a GitHub outage.
func (s *Service) checkPush(ctx context.Context, db pushSession, check pushCheck) error {
	src := check.src
	if len(check.rules) == 0 {
		return nil
	}
	q, err := s.pushPolicy(ctx, src.Tenant)
	if err != nil || q.Organization != src.Organization {
		return ErrPushUnavailable
	}
	verdicts := make([]pushauth.Verdict, len(check.rules))
	read := false
	for i, r := range check.rules {
		_, _, v := pushauth.Check(ctx, s.Projects.Accounts, r.approval(src))
		verdicts[i] = v
		read = read || v == pushauth.Permit
	}
	var head github.PushHead
	if read {
		head, err = s.openPush(ctx, src, nil)
		head.Access.Close(ctx)
	}
	reason := reasonFor(err)
	if !s.pushRetention(ctx, src.Tenant) {
		return ErrPushUnavailable
	}
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := loadPushSource(ctx, tx, src.Tenant, src.ID, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.Organization != src.Organization || current.ref() != src.ref() || !current.Checked.Equal(src.Checked) {
		return nil
	}
	if read && reason == "" && head.FullName != current.FullName {
		if _, err = tx.ExecContext(ctx, `UPDATE hosting_push_sources SET full_name=$3 WHERE tenant_id=$1 AND source_id=$2`, src.Tenant, src.ID, head.FullName); err != nil {
			return err
		}
	}
	for i, before := range check.rules {
		r, err := loadPushRule(ctx, tx, src.Tenant, before.Label, true)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if !r.Enabled || r.ID != before.ID || r.Revision != before.Revision || r.Source != src.ID {
			continue
		}
		e := pushEvent{pushMarker: r.marker(src), Trigger: "timer", Delivery: src.Delivery}
		if e.Delivery != "" {
			e.Trigger = "webhook"
		}
		switch verdicts[i] {
		case pushauth.Revoke:
			err = disablePush(ctx, tx, r, src, "policy", pushApprovalRevoked)
		case pushauth.Retry:
			err = blockPush(ctx, tx, r, e, pushPolicyUnavailable)
		case pushauth.Permit:
			if reason != "" {
				err = blockPush(ctx, tx, r, e, reason)
			} else {
				err = s.observePush(ctx, tx, r, e, head)
			}
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func blockPush(ctx context.Context, tx *sqlx.Tx, r pushRule, e pushEvent, reason pushReason) error {
	if r.Blocked == string(reason) {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE hosting_push_rules SET blocked_reason=$3
 WHERE tenant_id=$1 AND rule_id=$2 AND revision=$4 AND enabled`, r.Tenant, r.ID, reason, r.Revision)
	if err != nil {
		return err
	}
	e.Transition, e.Reason = "blocked", reason
	return e.append(ctx, tx)
}

// Only an authenticated, complete GitHub result can change desired work.
// A prior failure is sticky at an unchanged tip, including across restarts.
func (s *Service) observePush(ctx context.Context, tx *sqlx.Tx, r pushRule, e pushEvent, head github.PushHead) error {
	if r.Tip.Valid == !head.Missing && r.Tip.String == head.SHA {
		if r.Blocked == "" {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE hosting_push_rules SET blocked_reason='' WHERE tenant_id=$1 AND rule_id=$2 AND revision=$3`, r.Tenant, r.ID, r.Revision)
		if err != nil {
			return err
		}
		e.Transition, e.SHA = "resumed", head.SHA
		return e.append(ctx, tx)
	}
	var a pushApp
	if !head.Missing {
		var err error
		a, err = loadPushApp(ctx, tx, r.Tenant, r.Origin, false)
		if err != nil || !r.matchesSettings(a) {
			return blockPush(ctx, tx, r, e, pushDrift)
		}
	}
	if err := supersedeWaiting(ctx, tx, e); err != nil {
		return err
	}
	e.SHA = head.SHA
	switch {
	case head.Missing:
		e.Transition, e.Reason = "branch_deleted", pushDeleted
	case head.SHA == a.Commit:
		e.Transition, e.Release = "already_live", a.Active
	default:
		e.Transition = "waiting"
		err := tx.GetContext(ctx, &e.Run, `INSERT INTO hosting_push_runs(tenant_id,rule_id,rule_revision,sha,state,expected_active_id)
 VALUES($1,$2,$3,$4,'waiting',$5) RETURNING run_id`, r.Tenant, r.ID, r.Revision, e.SHA, a.Active)
		if err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE hosting_push_rules SET last_tip=NULLIF($3,''),desired_run_id=NULLIF($4,'')::uuid,blocked_reason=''
 WHERE tenant_id=$1 AND rule_id=$2 AND revision=$5 AND enabled`, r.Tenant, r.ID, e.SHA, e.Run, r.Revision)
	if err != nil {
		return err
	}
	return e.append(ctx, tx)
}

// One leader per gateway database. Take turns across instances. GitHub and
// policy requests are bounded and never hold an open source transaction.
func (s *Service) runPushReconciler(ctx context.Context) {
	var lead *sqlx.Conn
	defer func() { releaseLead(lead, pushLeaderLock) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	tenants := s.Projects.Instances.IDs()
	var nextPrune time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		lead = s.keepLead(ctx, lead, pushLeaderLock)
		if lead == nil {
			continue
		}
		now := time.Now()
		prune := !now.Before(nextPrune)
		if prune {
			nextPrune = now.Add(time.Minute)
		}
		for _, tenant := range tenants {
			if !s.PushEnabled(tenant) {
				continue
			}
			err := s.sweepPushSources(ctx, lead, tenant)
			if err != nil && !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
				// Never log remote diagnostics, installation identifiers or credentials.
				logError("push reconciliation", reasonFor(err))
			}
			work, cancel := context.WithTimeout(ctx, 20*time.Second)
			err = s.admitNextPush(work, lead, tenant)
			cancel()
			if err != nil && !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
				logError("push admission", reasonFor(err))
			}
			// History outlives a disabled rule or a deleted placement.
			if prune {
				if err := s.prunePushHistory(ctx, lead, tenant); err != nil && ctx.Err() == nil {
					slog.Warn("Hosting could not expire push deployment history")
				}
			}
		}
	}
}

// Drain due sources without sleeping a second between them. Give other
// instances and admissions a turn after one tick, even with a backlog.
func (s *Service) sweepPushSources(ctx context.Context, lead pushSession, tenant string) error {
	until := time.Now().Add(time.Second)
	for {
		work, cancel := context.WithTimeout(ctx, 20*time.Second)
		check, err := s.duePush(work, lead, tenant)
		if err == nil {
			err = s.checkPush(work, lead, check)
		}
		cancel()
		if err != nil || time.Now().After(until) {
			return err
		}
	}
}
