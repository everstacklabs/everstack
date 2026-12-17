package buckets

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/hosting/bucketlifecycle"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jmoiron/sqlx"
)

// DashboardConfig is assembled once at startup. Instances is the final
// attested subset, after checking the gateway, cell, quota and rollout.
// A maintenance-only worker uses the zero value's Access and no Dashboard.
type DashboardConfig struct {
	Projects     *projects.Store
	CanaryTenant string
	Instances    projects.Instances
	Receipts     *receipts.Store
	Lookup       func(context.Context, string) (*tenant.Config, error)
	Retention    func(context.Context) (bool, error)
}

type Dashboard struct {
	*Store
	config DashboardConfig
}

func NewDashboard(engine *Store, c DashboardConfig) (*Dashboard, error) {
	if engine == nil || engine.db == nil || engine.accounts == nil || engine.membership == nil ||
		engine.access == nil || engine.admission == nil || engine.blobs.client == nil ||
		c.Projects == nil || c.Projects.DB == nil || c.Projects.DB.DB != engine.db.DB || c.Projects.Accounts == nil ||
		c.Receipts == nil || c.Receipts.DB == nil || c.Receipts.DB.DB != engine.db.DB ||
		!c.Receipts.Cipher.HasKeyring() || !c.Projects.Guards.ProtectsBuckets() ||
		c.Lookup == nil || c.Retention == nil || len(c.Instances) == 0 {
		return nil, ErrUnavailable
	}
	for id := range c.Instances {
		if !c.enabled(id) {
			return nil, ErrUnavailable
		}
	}
	return &Dashboard{Store: engine, config: c}, nil
}

func (c DashboardConfig) enabled(instance string) bool {
	return c.Instances.Contains(instance) && canonicalID(instance) && c.Projects.EnabledFor(instance) &&
		(c.CanaryTenant == "" || c.CanaryTenant == instance) && c.Projects.Guards.ProtectsBuckets() &&
		c.Receipts != nil && c.Receipts.Cipher.HasKeyring() && c.Lookup != nil && c.Retention != nil
}

// ProjectsFor also lets the HTTP layer ensure that the project's registry
// and the dashboard refer to the same project store.
func (d *Dashboard) ProjectsFor(instance string) *projects.Store {
	if d == nil || !d.config.enabled(instance) {
		return nil
	}
	return d.config.Projects
}

func managedOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.ContainsAny(raw, "?#") ||
		(u.Port() != "" && u.Port() != "443") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	host := u.Hostname()
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !cellID.MatchString(label) {
			return false
		}
	}
	return true
}

// An active membership alone cannot extend a revoked cookie or an expired
// device session through a lock wait or file transfer. Recheck the original
// authenticated login, never a token supplied in the operation's payload.
func (c DashboardConfig) checkLogin(ctx context.Context, d entryaccess.Decision) error {
	db := c.Projects.Accounts
	if db == nil {
		return ErrUnavailable
	}
	if login, ok := deviceauth.VerifiedLogin(ctx, d.InstanceID); ok {
		if login.UserID != d.UserID || login.OrganizationID != d.OrgID || login.UserID != d.PlatformUserID {
			return ErrForbidden
		}
		revoked, err := deviceauth.CredentialsRevoked(ctx, db, login.UserID, login.IssuedAt)
		if err != nil {
			return ErrUnavailable
		}
		if revoked {
			return ErrForbidden
		}
		return nil
	}
	if err := sessionlive.Recheck(ctx, db, d.UserID); err != nil {
		if sessionlive.IsRejected(err) {
			return ErrForbidden
		}
		return ErrUnavailable
	}
	return nil
}

func (c DashboardConfig) resolve(ctx context.Context, instance string) (context.Context, entryaccess.Decision, error) {
	if !c.enabled(instance) || contextkeys.GetTenantID(ctx) != instance {
		return ctx, entryaccess.Decision{}, ErrNotFound
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok || !contextkeys.IsDashboardUser(ctx) || contextkeys.AgentHop(ctx) != 0 ||
		sandbox.IsAgentSandbox(ctx) || !entryaccess.HumanPrincipal(d.UserID) {
		return ctx, entryaccess.Decision{}, ErrForbidden
	}
	d, err := d.RequireVerified(ctx, instance)
	if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
		return ctx, entryaccess.Decision{}, ErrUnavailable
	}
	if err != nil || !validID(d.PlatformUserID) || !entryaccess.HumanPrincipal(d.PlatformUserID) || !canonicalID(d.OrgID) {
		return ctx, entryaccess.Decision{}, ErrForbidden
	}
	if err := c.checkLogin(ctx, d); err != nil {
		return ctx, entryaccess.Decision{}, err
	}
	tc, err := c.Lookup(ctx, instance)
	if err != nil || tc == nil || tc.InstanceID != instance || tc.OrganizationID != d.OrgID ||
		!canonicalID(tc.WorkspaceID) || d.WorkspaceID != "" && d.WorkspaceID != tc.WorkspaceID ||
		tc.PausedReason != nil || !managedOrigin(tc.GatewayURL) {
		return ctx, entryaccess.Decision{}, ErrUnavailable
	}
	if old := tenant.ConfigFromContext(ctx); old != nil &&
		(old.InstanceID != instance || old.OrganizationID != tc.OrganizationID || old.WorkspaceID != tc.WorkspaceID) {
		return ctx, entryaccess.Decision{}, ErrForbidden
	}
	ctx = tenant.WithConfig(ctx, tc)
	if _, err := planBytes(ctx, instance, d.OrgID); err != nil {
		return ctx, entryaccess.Decision{}, err
	}
	blocked, err := c.Retention(ctx)
	if err != nil || ctx.Err() != nil {
		return ctx, entryaccess.Decision{}, ErrUnavailable
	}
	if blocked || retention.Enabled(ctx) {
		return ctx, entryaccess.Decision{}, ErrForbidden
	}
	return ctx, d, nil
}

func (c DashboardConfig) permissions(ctx context.Context, instance string) Access {
	p := projects.Access(ctx, instance)
	return Access{Enabled: true, Read: p.Read, Delete: p.Delete,
		Production: p.Production && c.Projects.CanWriteEnvironment(ctx, instance, "production")}
}

// Access is the engine's admission callback. Re-resolve after each wait and
// after provider I/O. Never let an earlier plan pay for a later admission.
func (c DashboardConfig) Access(ctx context.Context, instance string) Access {
	current, _, err := c.resolve(ctx, instance)
	if err != nil {
		return Access{Unavailable: errors.Is(err, ErrUnavailable)}
	}
	before, now := tenant.ConfigFromContext(ctx), tenant.ConfigFromContext(current)
	if before == nil || before.PlanTier == nil || *before.PlanTier != *now.PlanTier || before.GatewayURL != now.GatewayURL {
		return Access{Unavailable: true}
	}
	return c.permissions(current, instance)
}

type Grant struct {
	Scope                                   Scope
	Cell                                    string
	Read, Write, DeleteFiles, DeleteBuckets bool
}

// Authorize obtains an uncached membership, including for local aliases,
// and intersects it with the permissions attached to this specific request.
// Callers use the returned context for the engine's independent rechecks.
func (d *Dashboard) Authorize(ctx context.Context, instance string) (context.Context, Grant, error) {
	if d.ProjectsFor(instance) == nil {
		return ctx, Grant{}, ErrNotFound
	}
	ctx, request, err := d.config.resolve(ctx, instance)
	if err != nil {
		return ctx, Grant{}, err
	}
	fresh, err := d.freshMembership(ctx, request)
	if err != nil {
		return ctx, Grant{}, err
	}
	tc := tenant.ConfigFromContext(ctx)
	// Entry access short-circuits organization owners and admins before
	// loading a workspace. The managed registry still checks that join for
	// all roles. A workspace-scoped member must match it explicitly.
	if fresh.WorkspaceID != tc.WorkspaceID &&
		(fresh.WorkspaceID != "" || fresh.Role != "owner" && fresh.Role != "admin") {
		return ctx, Grant{}, ErrForbidden
	}
	a := d.config.permissions(ctx, instance)
	both := func(op operation) bool { return permitted(request, op) && permitted(fresh, op) }
	g := Grant{
		Scope: Scope{Tenant: instance, Actor: request.PlatformUserID, Membership: fresh.MembershipID},
		Cell:  d.blobs.id, Read: a.Read && both(read), Write: a.Production && both(create),
		DeleteFiles: a.Production && both(deleteFile), DeleteBuckets: a.Production && a.Delete && both(deleteBucket),
	}
	if !g.Read && !g.Write && !g.DeleteFiles && !g.DeleteBuckets {
		return ctx, Grant{}, ErrForbidden
	}
	if err := d.ready(ctx, tc); err != nil {
		return ctx, Grant{}, err
	}
	return ctx, g, nil
}

// Capabilities and expanded reads must not register an instance as a side
// effect. A failed first create may have enrolled an otherwise empty scope.
// In that case the original binding still applies.
func (d *Dashboard) ready(ctx context.Context, tc *tenant.Config) error {
	return d.transaction(ctx, tc.InstanceID, func(tx *sqlx.Tx) error {
		location, err := d.location(ctx, tx)
		if err != nil {
			return ErrUnavailable
		}
		var open bool
		err = tx.GetContext(ctx, &open, `SELECT request_id IS NULL FROM hosting_bucket_fences WHERE tenant_id=$1`, tc.InstanceID)
		empty := errors.Is(err, sql.ErrNoRows)
		if empty {
			if requireEmptyScope(ctx, tx, tc.InstanceID) != nil {
				return ErrUnavailable
			}
		} else if err != nil || !open {
			return ErrUnavailable
		}
		r, err := bucketlifecycle.Lookup(ctx, d.accounts, tc.InstanceID)
		if empty && errors.Is(err, sql.ErrNoRows) && bucketlifecycle.CanEnroll(ctx, d.accounts, tc.InstanceID, tc.OrganizationID, tc.WorkspaceID) {
			return nil
		}
		if err != nil || r.Location != location || r.Organization != tc.OrganizationID || r.Workspace != tc.WorkspaceID ||
			r.Request != "" || r.Drained {
			return ErrUnavailable
		}
		return nil
	})
}
