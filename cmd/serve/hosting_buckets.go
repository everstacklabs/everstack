package serve

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	storagepkg "github.com/everstacklabs/everstack/internal/storage"
	managedstorage "github.com/everstacklabs/everstack/internal/storage/managed"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const (
	hostingBucketsShutdownTimeout = 10 * time.Second
	bucketWorkerInterval          = 30 * time.Second
	bucketWorkerPage              = 16
)

var errHostingBucketsInstances = errors.New("EVS_HOSTING_BUCKETS_INSTANCES must list explicit lowercase instance UUIDs that are also in EVS_HOSTING_PROJECTS_INSTANCES")

// bucketRollout is parsed once at startup. The switch decides whether the
// bucket engine and its cleanup worker run at all. The list decides which
// instances can use File storage (routes, capabilities and new files).
// Switch on with an empty list is the drain-only state: no instance can use
// File storage, but files already stored keep being cleaned up and an owner
// can still delete an instance that has them. Use it to turn buckets off.
type bucketRollout struct {
	Enabled   bool
	Instances projects.Instances
}

// hostingBucketsFromEnv reads EVS_HOSTING_BUCKETS_ENABLED and the exact
// EVS_HOSTING_BUCKETS_INSTANCES list. The list must sit inside the projects
// list and is narrowed to the app canary when one is configured. Off returns
// the zero rollout, which is exactly master.
//
// The cleanup worker is background work, so buckets run only where app
// workers run. Standby and recovery gateways have no runner and keep app
// workers off: they never run buckets, whatever the switch says, and never
// fail startup over it.
func hostingBucketsFromEnv(allowed projects.Instances) (bucketRollout, error) {
	if enabled, _ := envBoolValue("EVS_HOSTING_BUCKETS_ENABLED"); !enabled {
		return bucketRollout{}, nil
	}
	if workers, _ := envBoolValue("EVS_SANDBOX_APP_WORKERS_ENABLED"); !workers {
		logger.Warn("hosting: buckets stay off because app workers are off on this gateway")
		return bucketRollout{}, nil
	}
	r := bucketRollout{Enabled: true}
	raw := strings.TrimSpace(os.Getenv("EVS_HOSTING_BUCKETS_INSTANCES"))
	if raw == "" {
		return r, nil
	}
	listed, err := projects.ParseInstances(raw)
	if err != nil {
		return bucketRollout{}, errHostingBucketsInstances
	}
	for id := range listed {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed == uuid.Nil || parsed.String() != id || !allowed.Contains(id) {
			return bucketRollout{}, errHostingBucketsInstances
		}
	}
	if canary := strings.TrimSpace(os.Getenv("EVS_SANDBOX_APPS_CANARY_TENANT")); canary != "" {
		if !listed.Contains(canary) {
			return r, nil
		}
		listed = projects.Instances{canary: {}}
	}
	r.Instances = listed
	return r, nil
}

// hostingBuckets is everything startup supplies. Platform must be the
// verified platform pool (EVS_PLATFORM_DSN, or the shared pool in shared
// mode), never a fallback to the gateway database. Writers are every
// distinct pool that writes ordinary Storage usage.
type hostingBuckets struct {
	Rollout   bucketRollout
	Managed   bool
	Agents    *agents.Server
	Gateway   *sqlx.DB
	Platform  *sqlx.DB
	Writers   []*sqlx.DB
	Cell      *managedstorage.Cell
	Cipher    *encryption.CredentialCipher
	Retention func(context.Context) (bool, error)
	Report    func(error)
}

var errHostingBucketsUnavailable = errors.New("hosting: EVS_HOSTING_BUCKETS_ENABLED needs a managed gateway, the verified platform database, the gateway database and Everstack Storage (EVS_MANAGED_STORAGE_ENABLED)")

// wire builds one engine for the dashboard and the worker. For listed
// instances it first puts ordinary Storage under the shared plan limit, then
// installs the dashboard. It returns a stop function for shutdown, which
// cancels and joins the worker. Off does nothing at all.
func (b hostingBuckets) wire(ctx context.Context) (func(context.Context) error, error) {
	if !b.Rollout.Enabled {
		return nil, nil
	}
	if !b.Managed || b.Gateway == nil || b.Platform == nil || b.Platform.DB == b.Gateway.DB || b.Cell == nil || b.Agents == nil {
		return nil, errHostingBucketsUnavailable
	}
	lookup := placedSitesTenantConfig(b.Platform)
	var cfg buckets.DashboardConfig
	if len(b.Rollout.Instances) > 0 {
		store, canary := b.Agents.HostingProjectStore()
		if store == nil || store.DB == nil || store.DB.DB != b.Gateway.DB || b.Cipher == nil || b.Retention == nil {
			return nil, errHostingBucketsUnavailable
		}
		if _, err := registerBucketQuota(b.Writers, b.Rollout.Instances, lookup); err != nil {
			return nil, err
		}
		cfg = buckets.DashboardConfig{
			Projects: store, CanaryTenant: canary, Instances: b.Rollout.Instances,
			Receipts: &receipts.Store{DB: b.Gateway, Cipher: b.Cipher},
			Lookup:   lookup, Retention: b.Retention,
		}
	}
	// The zero config's Access denies every request and still lets the
	// worker clean up, which is the drain-only state.
	engine, err := buckets.New(buckets.Config{DB: b.Gateway, Accounts: b.Platform,
		Cell: *b.Cell, Private: true, Access: cfg.Access})
	if err != nil {
		return nil, err
	}
	if len(b.Rollout.Instances) > 0 {
		dashboard, err := buckets.NewDashboard(engine, cfg)
		if err != nil {
			return nil, err
		}
		b.Agents.HostingBuckets = dashboard
	}
	return startBucketWorker(ctx, engine, b.Report), nil
}

// registerBucketQuota registers each distinct writer pool once, so ordinary
// Storage enforces the same plan limit on the shared counter as buckets.
// Startup keeps the registrations for the life of the process: removing one
// would put ordinary Storage back on the uncapped path while buckets still
// count. The returned function is for tests and failed startups.
func registerBucketQuota(writers []*sqlx.DB, instances projects.Instances, lookup func(context.Context, string) (*tenant.Config, error)) (func(), error) {
	seen := map[*sql.DB]bool{}
	var removes []func()
	remove := func() {
		for _, r := range removes {
			r()
		}
	}
	for _, db := range writers {
		if db == nil || db.DB == nil || seen[db.DB] {
			continue
		}
		seen[db.DB] = true
		r, err := storagepkg.RegisterManagedQuota(db, storagepkg.ManagedQuotaConfig{
			ManagedGateway: true, Instances: instances.IDs(), Lookup: lookup,
		})
		if err != nil {
			remove()
			return nil, err
		}
		removes = append(removes, r)
	}
	if len(seen) == 0 {
		return nil, errHostingBucketsUnavailable
	}
	return remove, nil
}

// startBucketWorker runs the cleanup and drain worker on its own context so
// it keeps draining while writers shut down. It never logs keys, names or
// provider replies.
func startBucketWorker(ctx context.Context, engine *buckets.Store, report func(error)) func(context.Context) error {
	workerCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(bucketWorkerInterval)
		defer ticker.Stop()
		after := ""
		for {
			after = maintainBucketPage(workerCtx, engine, after, report)
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	stop := sync.OnceValue(func() error {
		cancel()
		wg.Wait()
		return nil
	})
	return func(shutdown context.Context) error { return bounded(shutdown, stop) }
}

// maintainBucketPage advances one page of registered instances. A failed
// instance still advances the cursor, so others make progress. A discovery
// error keeps the cursor.
func maintainBucketPage(ctx context.Context, engine *buckets.Store, after string, report func(error)) string {
	ids, err := engine.RegisteredTenants(ctx, after, bucketWorkerPage)
	if err != nil {
		if report != nil && ctx.Err() == nil {
			report(err)
		}
		return after
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return after
		}
		tick, cancel := context.WithTimeout(ctx, time.Minute)
		sweep, err := engine.Maintain(tick, id, bucketWorkerPage)
		cancel()
		if report != nil && (err != nil || sweep.Stuck > 0) && ctx.Err() == nil {
			if err == nil {
				err = errBucketCleanupStuck
			}
			report(err)
		}
		after = id
	}
	if len(ids) < bucketWorkerPage {
		return ""
	}
	return after
}

var errBucketCleanupStuck = errors.New("hosting: bucket cleanup has stuck files")
