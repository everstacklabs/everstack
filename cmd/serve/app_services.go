package serve

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices/kube"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func canManageAppVariables(ctx context.Context, tenant string) bool {
	return appServicePermission(ctx, tenant, appservices.Use)
}

// Never treat a shadow-mode admission, possession of an unrelated API key,
// or access to another instance in the organization as a database grant.
func appServicePermission(ctx context.Context, tenant string, action appservices.Action) bool {
	d, ok := entryaccess.RequestDecision(ctx)
	if !contextkeys.IsDashboardUser(ctx) || !ok {
		return false
	}
	d, ok = d.AwaitVerified(ctx, tenant)
	if !ok {
		return false
	}
	admin := d.Role == "owner" || d.Role == "admin"
	switch action {
	case appservices.View:
		return d.Perms.Has("sandboxes.read")
	case appservices.Use:
		return d.Perms.Has("sandboxes.write")
	case appservices.Connect:
		return d.Perms.Has("sandboxes.read") && d.Perms.Has("sandboxes.write")
	case appservices.Provision:
		return admin && d.Perms.Has("sandboxes.write")
	case appservices.Remove:
		return admin && d.Perms.Has("sandboxes.delete")
	}
	return false
}

type serviceAdmission struct {
	projects *projects.Store
	db       *sqlx.DB
	billing  func(context.Context, string) (bool, error)
	mu       sync.Mutex
	checks   map[string]*billingCheck
}

// A request decision is a snapshot. Never extend a tunnel using only the
// permission set that was current when the WebSocket was opened.
func (a *serviceAdmission) checkLogin(ctx context.Context, tenant, id string) error {
	policy := a.projects.For(tenant)
	if policy == nil {
		return appservices.ErrForbidden
	}
	login, ok := deviceauth.VerifiedLogin(ctx, tenant)
	if !ok || login.UserID != contextkeys.GetAuthenticatedUserID(ctx) {
		return appservices.ErrForbidden
	}
	revoked, err := deviceauth.CredentialsRevoked(ctx, a.db, login.UserID, login.IssuedAt)
	if err != nil {
		return appservices.ErrUnavailable
	}
	if revoked {
		return appservices.ErrForbidden
	}
	target := entryaccess.Target{InstanceID: tenant, OrganizationID: login.OrganizationID}
	ctx = entryaccess.ForRecheck(ctx)
	decision := entryaccess.Decide(ctx, a.db, login.UserID, target, "openai_bearer")
	d, policyErr := decision.RequireVerified(ctx, tenant)
	if errors.Is(policyErr, entryaccess.ErrPolicyUnavailable) {
		return appservices.ErrUnavailable
	}
	if policyErr != nil || d.PlatformUserID != login.UserID || d.OrgID != login.OrganizationID ||
		!d.Perms.Has("sandboxes.read") || !d.Perms.Has("sandboxes.write") || ctx.Err() != nil {
		return appservices.ErrForbidden
	}
	if err := policy.CheckDatabase(entryaccess.WithDecision(ctx, d), tenant, id); err != nil {
		if errors.Is(err, projects.ErrForbidden) {
			return appservices.ErrForbidden
		}
		return appservices.ErrUnavailable
	}
	return nil
}

type billingCheck struct {
	done    chan struct{}
	until   time.Time
	allowed bool
	err     error
}

// Check the authoritative managed instance on every refresh. The ordinary
// routing cache deliberately fails open on unknown instances, which is not
// appropriate for private links. Coalesce billing heartbeats per instance.
func (a *serviceAdmission) check(ctx context.Context, tenant string) (bool, error) {
	id, err := uuid.Parse(tenant)
	if err != nil || id == uuid.Nil || id.String() != tenant || tenantlive.Deleted(tenant) {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	active, err := a.instanceActive(ctx, tenant)
	if err != nil || !active {
		return false, err
	}
	a.mu.Lock()
	if ctx.Err() != nil {
		a.mu.Unlock()
		return false, ctx.Err()
	}
	now := time.Now()
	// An empty deadline marks a refresh in flight. Keep only those and
	// recent decisions, including when instances are permanently removed.
	for key, c := range a.checks {
		if !c.until.IsZero() && !now.Before(c.until) {
			delete(a.checks, key)
		}
	}
	check := a.checks[tenant]
	if check != nil && !check.until.IsZero() {
		a.mu.Unlock()
		return check.allowed, nil
	}
	if check == nil {
		if a.checks == nil {
			a.checks = make(map[string]*billingCheck)
		}
		check = &billingCheck{done: make(chan struct{})}
		a.checks[tenant] = check
		go a.refreshBilling(tenant, check)
	}
	a.mu.Unlock()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-check.done:
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if check.err != nil || !check.allowed {
			return false, check.err
		}
		// A pause or suspension can land while reporting usage.
		return a.instanceActive(ctx, tenant)
	}
}

func (a *serviceAdmission) instanceActive(ctx context.Context, tenant string) (bool, error) {
	var active bool
	err := a.db.GetContext(ctx, &active, `SELECT tc.status='active' AND mi.status IN ('running','degraded')
 AND NOT EXISTS (SELECT 1 FROM everstack.organization_suspensions s
    WHERE s.organization_id=mi.organization_id AND s.lifted_at IS NULL)
 FROM everstack.tenant_config tc JOIN everstack.managed_instances mi
 ON mi.id=tc.instance_id AND mi.organization_id=tc.organization_id AND mi.workspace_id=tc.workspace_id
 WHERE tc.instance_id=$1 AND mi.deleted_at IS NULL`, tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return active && err == nil, err
}

// The heartbeat belongs to this instance. Each caller may abandon the wait
// without canceling a peer's check. Even a stuck reporter can occupy only one
// in-flight slot and can never extend the last known decision.
func (a *serviceAdmission) refreshBilling(tenant string, check *billingCheck) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	allowed, err := a.billing(ctx, tenant)
	a.mu.Lock()
	defer a.mu.Unlock()
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		check.until = start.Add(15 * time.Second)
	} else {
		delete(a.checks, tenant)
	}
	check.allowed, check.err = allowed, err
	close(check.done)
}

func databaseScope(canary, tenant string, all bool, limit int, pool string) (int, error) {
	if limit < 1 || limit > 16 {
		return 0, errors.New("app services require an explicit per-instance limit between 1 and 16")
	}
	if all {
		slots, err := strconv.Atoi(pool)
		if tenant != "" || canary != "" || err != nil || slots < limit || slots > 16 {
			return 0, errors.New("shared app services require global app hosting, no canary and a pool covering the instance limit up to 16")
		}
		return slots, nil
	}
	if tenant == "" || pool != "" || (canary != "" && canary != tenant) {
		return 0, errors.New("app services require a single hosting-enabled instance or explicit shared access")
	}
	return 0, nil
}

func configureAppServices(s *apps.Service, platform *sqlx.DB, billing func(context.Context, string) (bool, error)) error {
	if enabled, _ := envBoolValue("EVS_SANDBOX_APP_SERVICES_ENABLED"); !enabled {
		return nil
	}
	if !s.VariablesEnabled() || platform == nil || billing == nil {
		return errors.New("app services require verified app variables, managed instance status and billing admission")
	}
	env := func(key string) string { return strings.TrimSpace(os.Getenv("EVS_SANDBOX_APP_SERVICES_" + key)) }
	tenant := env("TENANT")
	all, _ := envBoolValue("EVS_SANDBOX_APP_SERVICES_ALL_INSTANCES")
	limit, err := strconv.Atoi(env("LIMIT"))
	if err != nil {
		return errors.New("app services require an explicit per-instance limit")
	}
	slots, err := databaseScope(s.CanaryTenant, tenant, all, limit, env("POOL_LIMIT"))
	if err != nil {
		return err
	}
	size, err := strconv.Atoi(env("STORAGE_GIB"))
	if err != nil {
		return errors.New("app services require an explicit storage size")
	}
	// Only the dedicated in-cluster service account may manage databases.
	// Never fall back to a developer or node's ambient kubeconfig.
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return errors.New("app services require an in-cluster service account")
	}
	cfg.QPS, cfg.Burst = 40, 80
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return errors.New("cannot initialize app service controller")
	}
	driver, err := kube.New(client, kube.Config{Namespace: env("NAMESPACE"), GatewayNamespace: env("GATEWAY_NAMESPACE"), StorageClass: env("STORAGE_CLASS"), StorageGiB: size, PostgresImage: env("POSTGRES_IMAGE"), RedisImage: env("REDIS_IMAGE")})
	if err != nil {
		return err
	}
	admission := &serviceAdmission{db: platform, billing: billing, projects: s.Projects}
	manager := &appservices.Manager{Tenant: tenant, AllInstances: all, PoolLimit: slots,
		DB: s.DB, Cipher: s.Cipher, Driver: driver, Limit: limit, StorageGiB: size,
		Authorize: appServicePermission, CheckAccess: admission.check, CheckLogin: admission.checkLogin}
	if s.Projects != nil {
		manager.ProductionRecheckInterval = sandbox.ProductionRecheckInterval
	}
	if all {
		manager.HasStorage, err = driver.StaticPool(env("VOLUME_PREFIX"), slots)
		if err != nil {
			return err
		}
	}
	s.Databases = manager
	return nil
}
