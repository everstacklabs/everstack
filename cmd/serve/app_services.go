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

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices"
	"github.com/everstacklabs/everstack/internal/sandbox/appservices/kube"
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
	case appservices.Provision:
		return admin && d.Perms.Has("sandboxes.write")
	case appservices.Remove:
		return admin && d.Perms.Has("sandboxes.delete")
	}
	return false
}

type serviceAdmission struct {
	db      *sqlx.DB
	tenant  string
	billing func(context.Context, string) (bool, error)
	mu      sync.Mutex
	allowed bool
	until   time.Time
}

type billingCheck struct {
	done    chan struct{}
	allowed bool
	err     error
}

// Check the authoritative managed instance on every refresh. The ordinary
// routing cache deliberately fails open on unknown instances, which is not
// appropriate for private links. Coalesce billing heartbeats per instance.
func (a *serviceAdmission) check(ctx context.Context, tenant string) (bool, error) {
	if tenant == "" || tenant != a.tenant || tenantlive.Deleted(tenant) {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	active, err := a.instanceActive(ctx)
	if err != nil || !active {
		return false, err
	}
	a.mu.Lock()
	if ctx.Err() != nil {
		a.mu.Unlock()
		return false, ctx.Err()
	}
	if time.Now().Before(a.until) {
		allowed := a.allowed
		a.mu.Unlock()
		return allowed, nil
	}
	check := a.pending
	if check == nil {
		check = &billingCheck{done: make(chan struct{})}
		a.pending = check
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
		return a.instanceActive(ctx)
	}
}

func (a *serviceAdmission) instanceActive(ctx context.Context) (bool, error) {
	var active bool
	err := a.db.GetContext(ctx, &active, `SELECT tc.status='active' AND mi.status IN ('running','degraded')
 AND NOT EXISTS (SELECT 1 FROM everstack.organization_suspensions s
    WHERE s.organization_id=mi.organization_id AND s.lifted_at IS NULL)
 FROM everstack.tenant_config tc JOIN everstack.managed_instances mi
 ON mi.id=tc.instance_id AND mi.organization_id=tc.organization_id AND mi.workspace_id=tc.workspace_id
 WHERE tc.instance_id=$1 AND mi.deleted_at IS NULL`, a.tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return active && err == nil, err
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
	if tenant == "" || (s.CanaryTenant != "" && s.CanaryTenant != tenant) {
		return errors.New("app services require a single hosting-enabled instance")
	}
	limit, err := strconv.Atoi(env("LIMIT"))
	if err != nil || limit < 1 || limit > 16 {
		return errors.New("app services require an explicit limit between 1 and 16")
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
	s.Databases = &appservices.Manager{Tenant: tenant, DB: s.DB, Cipher: s.Cipher, Driver: driver, Limit: limit, StorageGiB: size, Authorize: appServicePermission, CheckAccess: admission.check}
	return nil
}
