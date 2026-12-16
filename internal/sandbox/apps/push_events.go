package apps

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
)

// Controller decisions depend on typed reasons, never on human-readable text.
type pushReason string

const (
	pushPolicyUnavailable pushReason = "policy_unavailable"
	pushGitHubUnavailable pushReason = "github_unavailable"
	pushPrivateDenied     pushReason = "private_repo_denied"
	pushBindingChanged    pushReason = "binding_unavailable"
	pushSuperseded        pushReason = "push_superseded"
	pushRunMissing        pushReason = "push_run_missing"
	pushApprovalRevoked   pushReason = "approval_revoked"
	pushDisabled          pushReason = "disabled"
	pushDrift             pushReason = "settings_changed"
	pushDeleted           pushReason = "branch_deleted"
	pushBusy              pushReason = "checkout_busy"
	pushPaused            pushReason = "compute_paused"
	pushBilling           pushReason = "billing_required"
	pushCheckoutFailed    pushReason = "checkout_failed"
	pushBuildFailed       pushReason = "build_failed"
	pushStartFailed       pushReason = "start_failed"
	pushUnhealthy         pushReason = "unhealthy"
	pushSHAMismatch       pushReason = "sha_mismatch"
	pushExhausted         pushReason = "retry_exhausted"
	pushPortBusy          pushReason = "port_busy"
)

func (r pushReason) Error() string { return string(r) }

func (r pushReason) temporary() bool {
	switch r {
	case pushBusy, pushPaused, pushPolicyUnavailable, pushGitHubUnavailable, pushPortBusy:
		return true
	}
	return false
}

func reasonFor(err error) pushReason {
	var reason pushReason
	switch {
	case err == nil:
		return ""
	case errors.As(err, &reason):
		return reason
	case errors.Is(err, sandbox.ErrGitCheckoutBusy):
		return pushBusy
	case errors.Is(err, sandbox.ErrTenantPaused):
		return pushPaused
	case errors.Is(err, sandbox.ErrSandboxBillingRequired):
		return pushBilling
	case errors.Is(err, github.ErrPushPrivate):
		return pushPrivateDenied
	case errors.Is(err, github.ErrPushBinding):
		return pushBindingChanged
	case errors.Is(err, github.ErrRepositoryAccess):
		return pushGitHubUnavailable
	case errors.Is(err, ErrPushConflict), errors.Is(err, ErrVariablesChanged):
		return pushDrift
	default:
		return pushPolicyUnavailable
	}
}

// A pause or a billing change can arrive after the preflight check. Retain
// those typed errors through checkout, the port probe, build and startup.
func commandReason(err error, fallback pushReason) pushReason {
	switch r := reasonFor(err); r {
	case pushPaused, pushBilling, pushBusy, pushGitHubUnavailable:
		return r
	}
	return fallback
}

// The release spec retains this marker even after a cascading placement
// deletion. Only internal admission can create one. Public Source has no marker.
type pushMarker struct {
	Tenant, Project, Environment, Placement, Origin, Incarnation, Label string
	Rule, Source, Run, Approver, SHA, Organization                      string
	Revision                                                            int64
	Ref                                                                 github.PushRef
}

func (r pushRule) marker(src pushSource) pushMarker {
	return pushMarker{Tenant: r.Tenant, Project: r.Project, Environment: r.Environment, Placement: r.Placement,
		Origin: r.Origin, Incarnation: r.Incarnation, Label: r.Label, Rule: r.ID, Revision: r.Revision, Source: src.ID, Ref: src.ref(), Approver: r.User, Organization: src.Organization}
}

type pushEvent struct {
	pushMarker
	Actor, Trigger, Delivery, Transition, Release string
	Reason                                        pushReason
	Attempt                                       int
}

func (e pushEvent) append(ctx context.Context, tx *sqlx.Tx) error {
	if e.Actor == "" {
		e.Actor = "github_push"
	}
	if e.Trigger == "" {
		e.Trigger = "controller"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO hosting_push_events
 (tenant_id,project_id,environment_id,placement_id,sandbox_id,incarnation,app_label,actor_id,approver_id,
 trigger_kind,delivery_id,source_id,branch,repository_id,rule_id,rule_revision,run_id,attempt,release_id,sha,transition,reason)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11,''),NULLIF($12,'')::uuid,$13,NULLIF($14::bigint,0),$15,$16,
 NULLIF($17,'')::uuid,$18,NULLIF($19,''),$20,$21,$22)`,
		e.Tenant, e.Project, e.Environment, e.Placement, e.Origin, e.Incarnation, e.Label, e.Actor, e.Approver, e.Trigger, e.Delivery, e.Source,
		e.Ref.Branch, e.Ref.RepositoryID, e.Rule, e.Revision, e.Run, e.Attempt, e.Release, e.SHA, e.Transition, e.Reason)
	return err
}

// PushOutcome is the bounded, credential-free deploy-list projection.
type PushOutcome struct {
	At         time.Time  `json:"at"`
	Run        string     `json:"run_id,omitempty"`
	Release    string     `json:"release_id,omitempty"`
	Branch     string     `json:"branch,omitempty"`
	SHA        string     `json:"sha,omitempty"`
	Transition string     `json:"transition"`
	Reason     pushReason `json:"reason,omitempty"`
	Attempt    int        `json:"attempt,omitempty"`
}

func pushOutcomes(ctx context.Context, db sqlx.QueryerContext, a pushApp) ([]PushOutcome, error) {
	var events []PushOutcome
	err := sqlx.SelectContext(ctx, db, &events, `SELECT occurred_at AS at,COALESCE(run_id::text,'') AS run,COALESCE(release_id,'') AS release,
 branch,sha,transition,reason,attempt FROM hosting_push_events
 WHERE tenant_id=$1 AND placement_id=$2 AND app_label=$3 AND sandbox_id=$4 AND incarnation=$5
 ORDER BY occurred_at DESC,event_id DESC LIMIT 20`, a.Tenant, a.Placement, a.Label, a.Origin, a.Incarnation)
	return events, err
}

func supersedeWaiting(ctx context.Context, tx *sqlx.Tx, e pushEvent) error {
	err := tx.QueryRowxContext(ctx, `UPDATE hosting_push_runs SET state='superseded', reason=$3
 WHERE tenant_id=$1 AND rule_id=$2 AND state='waiting' AND rule_revision=$4
 RETURNING run_id,sha,attempts`, e.Tenant, e.Rule, pushSuperseded, e.Revision).Scan(&e.Run, &e.SHA, &e.Attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	e.Transition, e.Reason = "superseded", pushSuperseded
	return e.append(ctx, tx)
}

func detachPushSource(ctx context.Context, tx *sqlx.Tx, tenant, id string) error {
	if id == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM hosting_push_sources s WHERE s.tenant_id=$1 AND s.source_id=$2
 AND NOT EXISTS (SELECT 1 FROM hosting_push_rules r WHERE r.tenant_id=$1 AND r.source_id=s.source_id)`, tenant, id)
	return err
}

// The caller holds the source and rule locks. Never clear a pending pointer.
// Revocation must commit even when the admission or promotion itself fails.
func disablePush(ctx context.Context, tx *sqlx.Tx, r pushRule, src pushSource, actor string, reason pushReason) error {
	e := pushEvent{pushMarker: r.marker(src), Actor: actor, Transition: "disabled", Reason: reason, Trigger: "settings"}
	if reason == pushApprovalRevoked {
		e.Transition, e.Trigger = "revoked", "policy"
	}
	if err := supersedeWaiting(ctx, tx, e); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE hosting_push_rules SET enabled=false,revision=revision+1,source_id=NULL,
 desired_run_id=NULL,disabled_at=clock_timestamp(),disabled_by=$4,blocked_reason=$5
 WHERE tenant_id=$1 AND rule_id=$2 AND revision=$3 AND enabled`, r.Tenant, r.ID, r.Revision, actor, reason)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrPushConflict
	}
	if err = e.append(ctx, tx); err != nil {
		return err
	}
	return detachPushSource(ctx, tx, r.Tenant, r.Source)
}
