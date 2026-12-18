package projects

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/authority"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	"github.com/everstacklabs/everstack/internal/hosting/registry"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// ProductConfig has no global placement switch. Each native service registers
// its own exact subset only when it can enforce Production on every write.
type ProductConfig struct {
	Projects     *Store
	CanaryTenant string
	Accounts     *sqlx.DB // platform memberships, possibly separate from Projects.Accounts (logins)
	Receipts     *receipts.Store
	Lookup       func(context.Context, string) (*tenant.Config, error)
	Retention    func(context.Context) (bool, error)
}

type Products struct {
	config  ProductConfig
	wiring  registry.Wiring
	sources map[string]productSource
}

// All SQL is supplied by typed adapters in this package. A source projects
// id, created_at, name, status and an allowlisted JSON summary for $1's UUID.
// Its lock must verify the live row and coordinate with native writers.
type productSource struct {
	kind      string
	instances Instances
	rows      string
	decode    func([]byte) (any, error)
	lock      func(context.Context, *sqlx.Tx, string, string) (time.Time, error)
}

var productKinds = [...]string{"site", "function", "agent"}

func productUUID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && u.String() == id
}

func NewProducts(c ProductConfig) (*Products, error) {
	s := c.Projects
	if s == nil || s.DB == nil || s.Accounts == nil || c.Accounts == nil || c.Lookup == nil || c.Retention == nil ||
		c.Receipts == nil || c.Receipts.DB == nil || c.Receipts.DB.DB != s.DB.DB || !c.Receipts.Cipher.HasKeyring() ||
		!s.protectsProducts() {
		return nil, errAccessUnavailable
	}
	return &Products{config: c, sources: make(map[string]productSource)}, nil
}

func (p *Products) register(db *sqlx.DB, source productSource) error {
	if p == nil || db == nil || db.DB != p.config.Projects.DB.DB || p.config.Projects.Products != p ||
		!slices.Contains(productKinds[:], source.kind) || source.rows == "" || source.decode == nil || source.lock == nil ||
		len(source.instances) == 0 {
		return errAccessUnavailable
	}
	for id := range source.instances {
		if !p.config.Projects.EnabledFor(id) || p.config.CanaryTenant != "" && p.config.CanaryTenant != id {
			return errAccessUnavailable
		}
	}
	var err error
	p.wiring.Register(func() {
		if _, exists := p.sources[source.kind]; exists {
			err = ErrConflict
			return
		}
		source.instances = maps.Clone(source.instances)
		p.sources[source.kind] = source
	})
	return err
}

// Enabled is the immutable rollout decision, including for native writers.
// A transient authorization failure must never turn off the native guard.
func (p *Products) Enabled(instance, kind string) bool {
	if p == nil || !productUUID(instance) {
		return false
	}
	p.wiring.Freeze()
	return p.sources[kind].instances.Contains(instance)
}

func (p *Products) Available(instance string) bool {
	for _, kind := range productKinds {
		if p.Enabled(instance, kind) {
			return true
		}
	}
	return false
}

type productIdentity struct {
	instance, organization, workspace, actor, membership string
}

type productUser struct {
	productIdentity
	request, fresh entryaccess.Decision
	production     bool
}

func (u productUser) has(permission string) bool {
	return u.request.Perms.Has(permission) && u.fresh.Perms.Has(permission)
}

// user intersects the initiating decision with a fresh membership, registry
// binding, retention policy and original login. Check again after lock waits.
func (p *Products) user(ctx context.Context, instance string) (productUser, error) {
	if !p.Available(instance) || p.config.Projects.For(instance) == nil || p.config.Projects.Products != p ||
		contextkeys.GetTenantID(ctx) != instance {
		return productUser{}, ErrNotFound
	}
	d, ok := entryaccess.RequestDecision(ctx)
	if !ok || !contextkeys.IsDashboardUser(ctx) || contextkeys.AgentHop(ctx) != 0 || sandbox.IsAgentSandbox(ctx) ||
		!entryaccess.HumanPrincipal(d.UserID) {
		return productUser{}, ErrForbidden
	}
	d, err := d.RequireVerified(ctx, instance)
	if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
		return productUser{}, errAccessUnavailable
	}
	if err != nil || !productUUID(d.OrgID) || !validID(d.PlatformUserID) || !entryaccess.HumanPrincipal(d.PlatformUserID) {
		return productUser{}, ErrForbidden
	}
	tc, err := p.config.Lookup(ctx, instance)
	if err != nil || tc == nil || tc.Status != "active" || tc.PausedAt != nil || tc.PausedReason != nil ||
		tc.InstanceID != instance || tc.OrganizationID != d.OrgID || !productUUID(tc.WorkspaceID) {
		return productUser{}, errAccessUnavailable
	}
	if old := tenant.ConfigFromContext(ctx); old != nil && (old.InstanceID != instance ||
		old.OrganizationID != d.OrgID || old.WorkspaceID != tc.WorkspaceID) {
		return productUser{}, ErrForbidden
	}
	ctx = tenant.WithConfig(ctx, tc)
	blocked, err := p.config.Retention(ctx)
	if err != nil || ctx.Err() != nil {
		return productUser{}, errAccessUnavailable
	}
	if blocked || retention.Enabled(ctx) {
		return productUser{}, ErrForbidden
	}
	switch authority.RecheckLogin(ctx, p.config.Projects.Accounts, d) {
	case authority.Revoke:
		return productUser{}, ErrForbidden
	case authority.Retry:
		return productUser{}, errAccessUnavailable
	}
	// A concurrent identical request can share a lookup that started before
	// this one, which DecideMembership refuses. Start one fresh lookup then.
	target := entryaccess.Target{InstanceID: instance, OrganizationID: d.OrgID}
	f := entryaccess.DecideMembership(ctx, p.config.Accounts, d.PlatformUserID, target)
	if f.Unavailable && ctx.Err() == nil {
		f = entryaccess.DecideMembership(ctx, p.config.Accounts, d.PlatformUserID, target)
	}
	if ctx.Err() != nil || f.Unavailable || !f.Known || f.Mode == entryaccess.Off {
		return productUser{}, errAccessUnavailable
	}
	admin := f.Role == "owner" || f.Role == "admin"
	if !f.VerifiedFor(instance) || f.OrgID != d.OrgID || f.PlatformUserID != d.PlatformUserID || f.UserID != d.PlatformUserID ||
		!validID(f.MembershipID) || d.MembershipID != "" && d.MembershipID != f.MembershipID ||
		d.WorkspaceID != "" && d.WorkspaceID != f.WorkspaceID ||
		f.WorkspaceID != tc.WorkspaceID && (!admin || f.WorkspaceID != "") {
		return productUser{}, ErrForbidden
	}
	return productUser{
		productIdentity: productIdentity{instance, d.OrgID, tc.WorkspaceID, d.PlatformUserID, f.MembershipID},
		request:         d, fresh: f,
		production: admin && f.Perms.Has("sandboxes.write") && p.config.Projects.CanWriteEnvironment(ctx, instance, "production"),
	}, nil
}

// ProductAccess is scoped to one request and one instance. Its zero value
// allows a bucket-only read and never makes a native source visible.
type ProductAccess struct {
	products *Products
	productIdentity
	sources []productSource
	write   map[string]bool
}

func (a ProductAccess) Any() bool { return len(a.sources) > 0 }
func (a ProductAccess) Read(kind string) bool {
	return slices.ContainsFunc(a.sources, func(s productSource) bool { return s.kind == kind })
}
func (a ProductAccess) Place(kind string) bool { return a.write[kind] }

func (p *Products) Authorize(ctx context.Context, instance string) (ProductAccess, error) {
	u, err := p.user(ctx, instance)
	if err != nil {
		return ProductAccess{}, err
	}
	if !Access(ctx, instance).Read || !u.has("sandboxes.read") {
		return ProductAccess{}, ErrForbidden
	}
	a := ProductAccess{products: p, productIdentity: u.productIdentity, write: make(map[string]bool)}
	for _, kind := range productKinds {
		if p.Enabled(instance, kind) && u.has(kind+"s.read") {
			a.sources = append(a.sources, p.sources[kind])
			a.write[kind] = u.production && u.has(kind+"s.write")
		}
	}
	return a, nil
}

func (a ProductAccess) Recheck(ctx context.Context) error {
	if !a.Any() {
		return nil
	}
	fresh, err := a.products.Authorize(ctx, a.instance)
	if err != nil {
		return err
	}
	if fresh.productIdentity != a.productIdentity {
		return ErrForbidden
	}
	for _, source := range a.sources {
		if !fresh.Read(source.kind) {
			return ErrForbidden
		}
	}
	return nil
}
