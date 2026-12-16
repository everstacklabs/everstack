package apps

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type PushSettings struct {
	Instance     string        `json:"instance_id"`
	AppName      string        `json:"app_name"`
	ProjectName  string        `json:"project_name"`
	Enabled      bool          `json:"enabled"`
	Revision     int64         `json:"revision"`
	CanEdit      bool          `json:"can_edit"`
	Placement    string        `json:"placement_id"`
	Project      string        `json:"project_id"`
	Environment  string        `json:"environment_id"`
	Active       string        `json:"active_release_id"`
	Digest       string        `json:"settings_digest"`
	Installation string        `json:"installation_id,omitempty"`
	Repository   string        `json:"repository_id,omitempty"`
	FullName     string        `json:"full_name"`
	Branch       string        `json:"branch"`
	Build        string        `json:"build"`
	Start        string        `json:"start"`
	Port         int           `json:"port"`
	OtherPort    int           `json:"other_port"`
	Variables    []string      `json:"variable_names,omitempty"`
	Services     []string      `json:"service_ids,omitempty"`
	EnabledBy    string        `json:"enabled_by,omitempty"`
	EnabledAt    *time.Time    `json:"enabled_at,omitempty"`
	DisabledAt   *time.Time    `json:"disabled_at,omitempty"`
	Events       []PushOutcome `json:"events,omitempty"`
}

type PushChange struct {
	Enabled      *bool  `json:"enabled"`
	Revision     *int64 `json:"expected_revision"`
	Placement    string `json:"placement_id"`
	Active       string `json:"expected_active_release_id"`
	Digest       string `json:"settings_digest"`
	Installation string `json:"installation_id"`
	Repository   string `json:"repository_id"`
	Branch       string `json:"branch"`
	Port         int    `json:"port"`
	OtherPort    int    `json:"other_port"`
	Confirmed    bool   `json:"confirm_production"`
}

func (s *Service) GetPushSettings(ctx context.Context, tenant, id string) (PushSettings, error) {
	if !s.PushEnabled(tenant) {
		return PushSettings{}, projects.ErrNotFound
	}
	if _, err := pushHuman(ctx, tenant, false); err != nil {
		return PushSettings{}, err
	}
	if !s.pushRetention(ctx, tenant) {
		return PushSettings{}, ErrPushUnavailable
	}
	if !s.CanAccessMachine(ctx, tenant, id) {
		return PushSettings{}, projects.ErrNotFound
	}
	return s.readPushSettings(ctx, tenant, id)
}

func (s *Service) readPushSettings(ctx context.Context, tenant, id string) (PushSettings, error) {
	tx, err := s.DB.BeginTxx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return PushSettings{}, err
	}
	defer tx.Rollback()
	a, err := loadPushApp(ctx, tx, tenant, id, false)
	if err != nil {
		return PushSettings{}, err
	}
	name, _ := sandbox.GitHubCloneURL(a.Config.Repo)
	out := PushSettings{Instance: tenant, AppName: a.AppName, ProjectName: a.ProjectName, Placement: a.Placement, Project: a.Project, Environment: a.Environment, Active: a.Active, Digest: a.Digest,
		FullName: strings.TrimSuffix(strings.TrimPrefix(name, "https://github.com/"), ".git"), Port: a.Port,
		Branch: a.Config.Ref, Build: a.Config.Build, Start: a.Config.Start, Services: a.Services,
		CanEdit: projects.Access(ctx, tenant).Production}
	if out.Branch == "HEAD" || commitPattern.MatchString(out.Branch) {
		out.Branch = ""
	}
	if a.Config.InstallationID > 0 {
		out.Installation = strconv.FormatInt(a.Config.InstallationID, 10)
	}
	if out.CanEdit && a.Version != "" {
		if !s.CanManageVariables(ctx, tenant) {
			return PushSettings{}, projects.ErrForbidden
		}
		env, err := s.reviewedEnvironment(ctx, tx, a)
		if err != nil {
			return PushSettings{}, err
		}
		for _, v := range env {
			out.Variables = append(out.Variables, v.Name)
		}
	}
	r, err := loadPushRule(ctx, tx, tenant, a.Label, false)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PushSettings{}, err
	}
	if err == nil {
		if !r.matches(a) {
			return PushSettings{}, ErrPushConflict
		}
		out.Enabled, out.Revision, out.EnabledBy, out.EnabledAt, out.DisabledAt = r.Enabled, r.Revision, r.User, &r.EnabledAt, r.DisabledAt
		out.OtherPort = r.nextPort(a.Port)
		if r.Enabled {
			src, err := loadPushSource(ctx, tx, tenant, r.Source, false)
			if err != nil {
				return PushSettings{}, err
			}
			out.Installation = strconv.FormatInt(src.Installation, 10)
			out.Repository = strconv.FormatInt(src.Repository, 10)
			out.FullName, out.Branch = src.FullName, src.Branch
		}
	}
	out.Events, err = pushOutcomes(ctx, tx, a)
	if err != nil {
		return PushSettings{}, err
	}
	return out, tx.Commit()
}

// The current row can represent an empty environment after removing the
// final variable. Any nonempty version must be the one currently serving.
func (s *Service) reviewedEnvironment(ctx context.Context, tx *sqlx.Tx, a pushApp) (environment, error) {
	if a.Version == "" {
		return nil, nil
	}
	var ciphertext string
	err := tx.GetContext(ctx, &ciphertext, `SELECT ciphertext FROM sandbox_app_environments
 WHERE tenant_id=$1 AND app_label=$2 AND version=$3 AND is_current`, a.Tenant, a.Label, a.Version)
	if err != nil {
		return nil, err
	}
	env, err := s.openEnvironment(a.Tenant, a.Label, a.Version, ciphertext)
	if err != nil {
		return nil, err
	}
	if (len(env) > 0 && a.Config.VariableVersion != a.Version) || env.linked() != a.Config.Linked {
		return nil, ErrPushConflict
	}
	return env, nil
}

func validPushPort(port int) bool { return port >= 1024 && port <= 65535 && port != 8080 }

func (c PushChange) source() (github.PushRef, error) {
	installation, err := strconv.ParseInt(c.Installation, 10, 64)
	if err != nil || installation <= 0 || strconv.FormatInt(installation, 10) != c.Installation {
		return github.PushRef{}, ErrPushInvalid
	}
	repo, err := strconv.ParseInt(c.Repository, 10, 64)
	if err != nil || repo <= 0 || strconv.FormatInt(repo, 10) != c.Repository ||
		!c.Confirmed || !github.ValidPushBranch(c.Branch) || !validPushPort(c.Port) || !validPushPort(c.OtherPort) ||
		c.Port == c.OtherPort || c.Active == "" || c.Placement == "" || c.Digest == "" {
		return github.PushRef{}, ErrPushInvalid
	}
	return github.PushRef{InstallationID: installation, RepositoryID: repo, Branch: c.Branch}, nil
}

func (c PushChange) matches(a pushApp) bool {
	return a.Pending == "" && c.Placement == a.Placement && c.Active == a.Active && c.Digest == a.Digest && a.Port == c.Port
}

func (s *Service) PutPushSettings(ctx context.Context, tenant, id string, c PushChange) (PushSettings, error) {
	if !s.PushEnabled(tenant) {
		return PushSettings{}, projects.ErrNotFound
	}
	login, err := pushHuman(ctx, tenant, true)
	if err != nil {
		return PushSettings{}, err
	}
	if !s.CanAccessMachine(ctx, tenant, id) {
		return PushSettings{}, projects.ErrNotFound
	}
	if c.Enabled == nil || c.Revision == nil || *c.Revision < 0 {
		return PushSettings{}, ErrPushInvalid
	}
	if !*c.Enabled {
		// Withdrawing consent uses the verified request and its retention
		// decision. It must not depend on GitHub, billing or a second
		// platform membership lookup.
		if retention.Enabled(ctx) {
			return PushSettings{}, ErrPushUnavailable
		}
		return s.turnOffPush(ctx, tenant, id, *c.Revision, login)
	}
	ref, err := c.source()
	if err != nil {
		return PushSettings{}, err
	}
	q, err := s.pushPolicy(ctx, tenant)
	if err != nil || login.OrgID != q.Organization {
		return PushSettings{}, ErrPushUnavailable
	}
	approval := pushauth.Approval{Instance: tenant, Organization: q.Organization, User: login.PlatformUserID}
	q.Ref = ref
	before, err := loadPushApp(ctx, s.DB, tenant, id, false)
	if err != nil {
		return PushSettings{}, err
	}
	if !c.matches(before) {
		return PushSettings{}, ErrPushConflict
	}
	q.ServingCommit = before.Commit
	head, err := s.Push.GitHub.OpenPushRepository(ctx, q)
	if err != nil {
		return PushSettings{}, err
	}
	head.Access.Close(ctx)
	if head.Missing || !commitPattern.MatchString(head.SHA) || head.Ref.InstallationID != q.Ref.InstallationID ||
		head.Ref.RepositoryID != q.Ref.RepositoryID || head.Ref.Branch != q.Ref.Branch || head.Ref.AppID <= 0 ||
		(head.Ref.TenantKey != tenant && head.Ref.TenantKey != q.Organization) {
		return PushSettings{}, ErrPushConflict
	}
	if err = s.approvePush(ctx, before, c, approval, head); err != nil {
		return PushSettings{}, err
	}
	return s.readPushSettings(ctx, tenant, id)
}

func (s *Service) confirmPush(ctx context.Context, a pushauth.Approval) (string, string, error) {
	membership, role, v := pushauth.Check(ctx, s.Projects.Accounts, a)
	if v == pushauth.Retry {
		return "", "", ErrPushUnavailable
	}
	if v != pushauth.Permit {
		return "", "", projects.ErrForbidden
	}
	return membership, role, nil
}

// Always lock the source before its rules. The app row serializes new grants.
func lockPushRule(ctx context.Context, tx *sqlx.Tx, tenant, label string) (pushRule, pushSource, error) {
	var src pushSource
	before, err := loadPushRule(ctx, tx, tenant, label, false)
	if errors.Is(err, sql.ErrNoRows) {
		return pushRule{}, src, nil
	}
	if err != nil {
		return before, src, err
	}
	if before.Source != "" {
		src, err = loadPushSource(ctx, tx, tenant, before.Source, true)
		if err != nil {
			return before, src, ErrPushConflict
		}
	}
	r, err := loadPushRule(ctx, tx, tenant, label, true)
	if err != nil || r.Revision != before.Revision || r.ID != before.ID || r.Source != before.Source {
		return r, src, ErrPushConflict
	}
	return r, src, nil
}

func (s *Service) approvePush(ctx context.Context, before pushApp, c PushChange, approval pushauth.Approval, head github.PushHead) error {
	tenant, id := before.Tenant, before.Origin
	tx, err := s.beginWrite(ctx, tenant, id, &projects.Publish{Pool: before.Config.Pool, Port: c.OtherPort}, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.Projects.CheckWrite(ctx, tx, tenant, id, &projects.Publish{Pool: before.Config.Pool, Port: c.Port}, false); err != nil {
		return err
	}
	a, err := loadPushApp(ctx, tx, tenant, id, true)
	if err != nil {
		return err
	}
	if !c.matches(a) || a.Label != before.Label || a.Commit != before.Commit || a.Incarnation != before.Incarnation {
		return ErrPushConflict
	}
	for _, m := range a.Config.Machines {
		if !s.CanAccessMachine(ctx, tenant, m.ID) {
			return projects.ErrForbidden
		}
	}
	old, previous, err := lockPushRule(ctx, tx, tenant, a.Label)
	if err != nil {
		return err
	}
	if !old.supportsSettings(a) || old.Revision != *c.Revision || (old.ID != "" && !old.matches(a)) {
		return ErrPushConflict
	}
	fresh, err := s.pushPolicy(ctx, tenant)
	if err != nil || fresh.Organization != approval.Organization {
		return ErrPushUnavailable
	}
	if head.Access != nil && !fresh.PrivateAllowed {
		return github.ErrPushPrivate
	}
	member, role, err := s.confirmPush(ctx, approval)
	if err != nil {
		return err
	}
	if a.Version != "" {
		if !s.CanManageVariables(ctx, tenant) {
			return projects.ErrForbidden
		}
		if _, err = s.reviewedEnvironment(ctx, tx, a); err != nil {
			return err
		}
	}
	if old.Enabled {
		e := pushEvent{pushMarker: old.marker(previous), Trigger: "settings", Actor: approval.User}
		if err = supersedeWaiting(ctx, tx, e); err != nil {
			return err
		}
		if previous.ref() != head.Ref {
			_, err = tx.ExecContext(ctx, `UPDATE hosting_push_rules SET source_id=NULL,enabled=false WHERE tenant_id=$1 AND rule_id=$2`, tenant, old.ID)
			if err != nil {
				return err
			}
			if err = detachPushSource(ctx, tx, tenant, previous.ID); err != nil {
				return err
			}
		}
	}
	src, err := claimPushSource(ctx, tx, tenant, approval.Organization, head)
	if err != nil {
		return err
	}
	rule := old.ID
	if rule == "" {
		rule = uuid.NewString()
	}
	var r pushRule
	err = tx.GetContext(ctx, &r, `INSERT INTO hosting_push_rules AS existing
 (tenant_id,rule_id,source_id,placement_id,project_id,environment_id,app_label,sandbox_id,incarnation,enabled,revision,
 enabled_by,membership_id,approved_role,confirmed_at,approved_release_id,settings_digest,variable_version,service_ids,port_a,port_b,last_tip)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,true,$10,$11,$12,$13,now(),$14,$15,$16,$17,$18,$19,$20)
 ON CONFLICT (tenant_id,rule_id) DO UPDATE SET
 source_id=EXCLUDED.source_id,enabled=true,revision=EXCLUDED.revision,enabled_by=EXCLUDED.enabled_by,
 membership_id=EXCLUDED.membership_id,approved_role=EXCLUDED.approved_role,enabled_at=now(),confirmed_at=now(),
 disabled_by=NULL,disabled_at=NULL,approved_release_id=EXCLUDED.approved_release_id,settings_digest=EXCLUDED.settings_digest,
 variable_version=EXCLUDED.variable_version,service_ids=EXCLUDED.service_ids,port_a=EXCLUDED.port_a,port_b=EXCLUDED.port_b,
 last_tip=EXCLUDED.last_tip,desired_run_id=NULL,blocked_reason=''
 WHERE existing.revision=EXCLUDED.revision-1 AND existing.placement_id=EXCLUDED.placement_id
 RETURNING `+ruleColumns, tenant, rule, src.ID, a.Placement, a.Project, a.Environment, a.Label, id, a.Incarnation,
		old.Revision+1, approval.User, member, role, a.Active, a.Digest, a.Version, pq.Array(a.Services), c.Port, c.OtherPort, head.SHA)
	if err != nil {
		return err
	}
	e := pushEvent{pushMarker: r.marker(src), Actor: r.User, Transition: "enabled", Trigger: "settings", Release: a.Active}
	e.SHA = head.SHA
	if err = e.append(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// A conflict with another instance returns no rows, even when the two
// instances share an organization or supply different installation IDs.
func claimPushSource(ctx context.Context, tx *sqlx.Tx, tenant, org string, head github.PushHead) (pushSource, error) {
	ref := head.Ref
	var src pushSource
	err := tx.GetContext(ctx, &src, `INSERT INTO hosting_push_sources AS existing
 (tenant_id,organization_id,github_tenant_key,app_id,installation_id,repository_id,full_name,branch)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT (github_tenant_key,repository_id,branch) DO UPDATE SET full_name=EXCLUDED.full_name
 WHERE existing.tenant_id=EXCLUDED.tenant_id AND existing.organization_id=EXCLUDED.organization_id
 AND existing.app_id=EXCLUDED.app_id AND existing.installation_id=EXCLUDED.installation_id
 RETURNING `+sourceColumns, tenant, org, ref.TenantKey, ref.AppID, ref.InstallationID, ref.RepositoryID, head.FullName, ref.Branch)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrPushConflict
	}
	return src, err
}

func (s *Service) turnOffPush(ctx context.Context, tenant, id string, revision int64, login entryaccess.Decision) (PushSettings, error) {
	tx, err := s.beginWrite(ctx, tenant, id, nil, false)
	if err != nil {
		return PushSettings{}, err
	}
	defer tx.Rollback()
	var label string
	if err = tx.GetContext(ctx, &label, `SELECT a.label FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 FOR UPDATE OF a`, tenant, id); err != nil {
		return PushSettings{}, projects.ErrNotFound
	}
	r, src, err := lockPushRule(ctx, tx, tenant, label)
	if err != nil {
		return PushSettings{}, err
	}
	if r.Enabled && src.Organization != login.OrgID {
		return PushSettings{}, projects.ErrNotFound
	}
	if r.Revision != revision {
		return PushSettings{}, ErrPushConflict
	}
	if r.Enabled {
		if err = disablePush(ctx, tx, r, src, login.PlatformUserID, pushDisabled); err != nil {
			return PushSettings{}, err
		}
		revision++
	}
	if err = tx.Commit(); err != nil {
		return PushSettings{}, err
	}
	out, err := s.readPushSettings(ctx, tenant, id)
	if errors.Is(err, projects.ErrNotFound) || errors.Is(err, ErrPushConflict) {
		return PushSettings{Revision: revision, CanEdit: true}, nil
	}
	return out, err
}
