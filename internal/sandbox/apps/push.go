package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/hosting/consentdigest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/pushauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/pkg/plans"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// PushDeploys is installed only after both rollout gates and the app canary.
// The platform pool used for policy is separate from the release transaction.
type PushDeploys struct {
	Accounts *sqlx.DB
	GitHub   interface {
		OpenPushRepository(context.Context, github.PushLookup) (github.PushHead, error)
	}
	Retention func(context.Context) (bool, error)
}

func (s *Service) PushEnabled(tenant string) bool {
	return s != nil && s.Push != nil && s.Projects.EnabledFor(tenant) &&
		(s.CanaryTenant == "" || s.CanaryTenant == tenant)
}

var (
	ErrPushUnavailable = errors.New("could not verify push deployment policy")
	ErrPushConflict    = errors.New("deployment settings changed or this source is unavailable")
	ErrPushInvalid     = errors.New("review the live release, repository, branch and two different ports")
)

func (s *Service) pushRetention(ctx context.Context, tenant string) bool {
	if !s.PushEnabled(tenant) || s.Push.Retention == nil {
		return false
	}
	zero, err := s.Push.Retention(contextkeys.WithTenantID(retention.WithoutPolicy(ctx), tenant))
	return !zero && err == nil && ctx.Err() == nil
}

// Re-resolve the exact managed instance and its current tier. A cached or
// last-known-good entitlement cannot authorize a private ref read.
func (s *Service) pushPolicy(ctx context.Context, tenant string) (github.PushLookup, error) {
	if !s.pushRetention(ctx, tenant) || s.Projects.Accounts == nil || s.Push.GitHub == nil {
		return github.PushLookup{}, ErrPushUnavailable
	}
	return currentPushPolicy(ctx, s.Projects.Accounts, tenant)
}

func currentPushPolicy(ctx context.Context, accounts *sqlx.DB, tenant string) (github.PushLookup, error) {
	var org, tier string
	err := accounts.QueryRowxContext(ctx, `SELECT mi.organization_id::text, o.plan_tier
 FROM everstack.managed_instances mi
 JOIN everstack.organizations o ON o.id=mi.organization_id
 JOIN everstack.tenant_config tc ON tc.instance_id=mi.id AND tc.organization_id=mi.organization_id AND tc.workspace_id=mi.workspace_id
 WHERE mi.id::text=$1 AND mi.deleted_at IS NULL`, tenant).Scan(&org, &tier)
	if err != nil || org == "" {
		return github.PushLookup{}, ErrPushUnavailable
	}
	catalog, err := plans.Embedded()
	if err != nil {
		return github.PushLookup{}, ErrPushUnavailable
	}
	ent, err := catalog.ResolveEntitlements(tier)
	if err != nil {
		return github.PushLookup{}, ErrPushUnavailable
	}
	return github.PushLookup{Instance: tenant, Organization: org, PrivateAllowed: ent.Features["sandbox_private_repo_deploy"]}, nil
}

// Serving replicas recover only the already published SHA. They need current
// ownership and repository access, but a later disable, branch deletion or
// rollout rollback must not replace that SHA or make it follow a new head.
func (s *Service) servingPushHead(ctx context.Context, j job) (github.PushHead, error) {
	m := j.Config.Push
	if j.Pending || m == nil || m.Tenant != j.Tenant || m.Label != j.Label || m.Origin != j.ID ||
		j.Commit != m.SHA || !commitPattern.MatchString(j.Commit) || j.Config.Ref != j.Commit {
		return github.PushHead{}, pushRunMissing
	}
	p := s.LivePush
	if p == nil {
		p = s.Push
	}
	if p == nil || p.GitHub == nil || p.Retention == nil {
		return github.PushHead{}, ErrPushUnavailable
	}
	zero, err := p.Retention(contextkeys.WithTenantID(retention.WithoutPolicy(ctx), j.Tenant))
	if zero || err != nil {
		return github.PushHead{}, ErrPushUnavailable
	}
	accounts := p.Accounts
	if accounts == nil && s.Projects != nil {
		accounts = s.Projects.Accounts
	}
	if accounts == nil {
		return github.PushHead{}, ErrPushUnavailable
	}
	q, err := currentPushPolicy(ctx, accounts, j.Tenant)
	if err != nil || q.Organization != m.Organization || (m.Ref.TenantKey != q.Organization && m.Ref.TenantKey != j.Tenant) {
		return github.PushHead{}, ErrPushUnavailable
	}
	q.Ref, q.ServingCommit = m.Ref, m.SHA
	return p.GitHub.OpenPushRepository(ctx, q)
}

// pushApp is the serving snapshot. It is never decoded from a request.
type pushApp struct {
	ProjectName, AppName                                                string
	Tenant, Origin, Label, Incarnation, Placement, Project, Environment string
	Active, Pending, Commit, Version                                    string
	Port                                                                int
	Revision                                                            int64
	KeepRunning                                                         bool
	Services                                                            pq.StringArray
	Raw                                                                 []byte
	Config                                                              spec   `db:"-"`
	Digest                                                              string `db:"-"`
}

const pushAppSQL = `SELECT a.tenant_id AS tenant,a.sandbox_id AS origin,a.label,a.incarnation,
 h.placement_id AS placement,h.project_id AS project,h.environment_id AS environment,p.name AS projectname,c.name AS appname,
 a.active_release AS active,COALESCE(a.pending_release,'') AS pending, a.port,a.revision,a.keep_running AS keeprunning,
 r.spec AS raw,r.commit_sha AS commit,COALESCE(v.version,'') AS version,
 ARRAY(SELECT l.service_id FROM sandbox_app_environment_services l
  WHERE l.tenant_id=$1 AND l.app_label=a.label AND l.version=v.version ORDER BY l.service_id) AS services
 FROM sandbox_apps a JOIN sandbox_instances s ON ` + sameApp + `
 JOIN hosting_placements h ON h.tenant_id=$1 AND h.sandbox_id=a.sandbox_id AND h.incarnation=a.incarnation
 JOIN hosting_projects p ON p.tenant_id=$1 AND p.id=h.project_id
 JOIN hosting_components c ON c.tenant_id=$1 AND c.project_id=h.project_id AND c.id=h.component_id
 JOIN hosting_environments e ON e.tenant_id=$1 AND e.project_id=h.project_id AND e.id=h.environment_id AND e.kind='production'
 JOIN sandbox_app_releases r ON r.id=a.active_release AND r.app_label=a.label AND r.state='live'
 LEFT JOIN sandbox_app_environments v ON v.tenant_id=$1 AND v.app_label=a.label AND v.is_current
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND a.published AND a.label LIKE 'app-%'
 AND s.destroyed_at IS NULL AND s.desired_state<>'terminated'`

func loadPushApp(ctx context.Context, q sqlx.QueryerContext, tenant, id string, lock bool) (pushApp, error) {
	var a pushApp
	query := pushAppSQL
	if lock {
		query += " FOR UPDATE OF a"
	}
	err := sqlx.GetContext(ctx, q, &a, query, tenant, id)
	if errors.Is(err, sql.ErrNoRows) {
		return a, projects.ErrNotFound
	}
	if err != nil {
		return a, err
	}
	c := &a.Config
	if json.Unmarshal(a.Raw, c) != nil || c.Worker || len(c.Machines) == 0 || len(c.Machines) != len(c.Pool)+1 ||
		c.Machines[0] != (machine{ID: id, Incarnation: a.Incarnation}) || !a.KeepRunning || a.Port != c.Port || c.Start == "" ||
		!commitPattern.MatchString(a.Commit) {
		return a, projects.ErrNotFound
	}
	if _, err := sandbox.GitHubCloneURL(c.Repo); err != nil {
		return a, projects.ErrNotFound
	}
	for i, peer := range c.Pool {
		if c.Machines[i+1].ID != peer || c.Machines[i+1].Incarnation == "" {
			return a, ErrPushConflict
		}
	}
	if (c.VariableVersion != "" && a.Version != c.VariableVersion) || c.Linked != (len(a.Services) > 0) {
		return a, ErrPushConflict
	}
	a.Digest = pushDigest(*c, a.KeepRunning, a.Version, a.Services)
	return a, nil
}

func pushDigest(c spec, keep bool, version string, services []string) string {
	return consentdigest.V1(consentdigest.V1Fields{
		Build: c.Build, Start: c.Start, Health: c.Health, Version: version, Keep: keep,
		Machines: c.Machines, Minimum: c.Minimum, RPM: c.RPM, Services: services,
	})
}

type pushSource struct {
	Tenant, ID, Organization, Key, FullName, Branch string
	App, Installation, Repository                   int64
	Checked                                         time.Time
	Delivery                                        string
}

func (src pushSource) ref() github.PushRef {
	return github.PushRef{TenantKey: src.Key, AppID: src.App, InstallationID: src.Installation, RepositoryID: src.Repository, Branch: src.Branch}
}

const sourceColumns = `tenant_id AS tenant,source_id AS id,organization_id AS organization,github_tenant_key AS key,
 app_id AS app,installation_id AS installation,repository_id AS repository,full_name AS fullname,branch,
 COALESCE(last_check_at,'epoch') AS checked,COALESCE(delivery_id,'') AS delivery`

func loadPushSource(ctx context.Context, q sqlx.QueryerContext, tenant, id string, lock bool) (pushSource, error) {
	query := "SELECT " + sourceColumns + " FROM hosting_push_sources WHERE tenant_id=$1 AND source_id=$2"
	if lock {
		query += " FOR UPDATE"
	}
	var src pushSource
	err := sqlx.GetContext(ctx, q, &src, query, tenant, id)
	return src, err
}

type pushRule struct {
	DigestVersion                                                                   sql.NullInt16
	Tenant, ID, Source, Placement, Project, Environment, Label, Origin, Incarnation string
	User                                                                            string `db:"user_id"`
	Membership, Role, Approved, Version, Digest, Desired, Blocked                   string
	Revision                                                                        int64
	Enabled                                                                         bool
	PortA, PortB                                                                    int
	Services                                                                        pq.StringArray
	Tip                                                                             sql.NullString
	EnabledAt                                                                       time.Time
	DisabledAt                                                                      *time.Time
}

func (r pushRule) approval(src pushSource) pushauth.Approval {
	return pushauth.Approval{Instance: r.Tenant, Organization: src.Organization, User: r.User, Membership: r.Membership}
}

func (r pushRule) matches(a pushApp) bool {
	return r.Tenant == a.Tenant && r.Placement == a.Placement && r.Project == a.Project && r.Environment == a.Environment &&
		r.Label == a.Label && r.Origin == a.Origin && r.Incarnation == a.Incarnation
}

// Only the v1 projection is executable here. Neither an identical digest
// under a newer profile nor a required extension can inherit this approval.
func (r pushRule) supportsSettings(a pushApp) bool {
	return (!r.DigestVersion.Valid || r.DigestVersion.Int16 == 1) && len(a.Config.Requires) == 0
}

func (r pushRule) matchesSettings(a pushApp) bool {
	return r.supportsSettings(a) && r.matches(a) && r.Digest == a.Digest && r.Version == a.Version && slices.Equal(r.Services, a.Services) &&
		(a.Port == r.PortA || a.Port == r.PortB)
}

func (r pushRule) nextPort(active int) int {
	if active == r.PortA {
		return r.PortB
	}
	return r.PortA
}

const ruleColumns = `tenant_id AS tenant,rule_id AS id,COALESCE(source_id::text,'') AS source,
 placement_id AS placement,project_id AS project,environment_id AS environment,app_label AS label,
 sandbox_id AS origin,incarnation,enabled,revision,enabled_by AS user_id,membership_id AS membership,
 approved_role AS role,approved_release_id AS approved,variable_version AS version,settings_digest AS digest,settings_digest_version AS digestversion,
 service_ids AS services,port_a AS porta,port_b AS portb,last_tip AS tip,COALESCE(desired_run_id::text,'') AS desired,
 blocked_reason AS blocked,enabled_at AS enabledat,disabled_at AS disabledat`

func loadPushRule(ctx context.Context, q sqlx.QueryerContext, tenant, label string, lock bool) (pushRule, error) {
	query := "SELECT " + ruleColumns + " FROM hosting_push_rules WHERE tenant_id=$1 AND app_label=$2"
	if lock {
		query += " FOR UPDATE"
	}
	var r pushRule
	err := sqlx.GetContext(ctx, q, &r, query, tenant, label)
	return r, err
}

// Only authenticated people may inspect or change consent. A worker never
// calls this function and never receives a login context.
func pushHuman(ctx context.Context, tenant string, write bool) (entryaccess.Decision, error) {
	if !contextkeys.IsDashboardUser(ctx) || sandbox.IsAgentSandbox(ctx) || contextkeys.AgentHop(ctx) != 0 {
		return entryaccess.Decision{}, projects.ErrForbidden
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok {
		return d, projects.ErrForbidden
	}
	d, err := d.RequireVerified(ctx, tenant)
	if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
		return d, ErrPushUnavailable
	}
	if err != nil || d.PlatformUserID == "" || d.OrgID == "" || !entryaccess.HumanPrincipal(d.PlatformUserID) ||
		(write && ((d.Role != "owner" && d.Role != "admin") || !d.Perms.Has("sandboxes.write"))) ||
		(!write && !d.Perms.Has("sandboxes.read")) {
		return d, projects.ErrForbidden
	}
	return d, nil
}

func (s *Service) openPush(ctx context.Context, src pushSource, admission *pushApp) (github.PushHead, error) {
	q, err := s.pushPolicy(ctx, src.Tenant)
	if err != nil || q.Organization != src.Organization || (src.Key != src.Tenant && src.Key != q.Organization) {
		return github.PushHead{}, ErrPushUnavailable
	}
	q.Ref, q.Admission = src.ref(), admission != nil
	if admission != nil && admission.Config.Push == nil {
		q.ServingCommit = admission.Commit
	}
	// Leave time in the reconciler's deadline to record a failed observation
	// or spend a retry. A GitHub timeout must not reset the run's budget.
	read, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	head, err := s.Push.GitHub.OpenPushRepository(read, q)
	if err != nil {
		return github.PushHead{}, err
	}
	if head.Ref != q.Ref || !strings.Contains(head.FullName, "/") || (!head.Missing && !commitPattern.MatchString(head.SHA)) ||
		(!q.PrivateAllowed && head.Access != nil) {
		head.Access.Close(ctx)
		return github.PushHead{}, github.ErrPushBinding
	}
	return head, nil
}
