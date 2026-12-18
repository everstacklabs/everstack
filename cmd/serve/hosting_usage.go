package serve

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/hosting/capabilities"
	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/usage"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox"
	sandboxapps "github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/jmoiron/sqlx"
)

// The worker drains queued proofs for up to five seconds after it stops.
const hostingUsageShutdownTimeout = 10 * time.Second

var errHostingUsageInstances = errors.New("EVS_HOSTING_USAGE_ENABLED requires a non-empty EVS_HOSTING_USAGE_INSTANCES of explicit comma-separated instance IDs")

// hostingUsageInstancesFromEnv returns the final exact usage set: the usage
// allowlist, which must sit inside the projects allowlist, narrowed to the app
// canary when one is configured. Off, or projects off, returns nil.
//
// Collection is background work, so it runs only where app workers run.
// Standby and recovery gateways have no runner and keep app workers off:
// they never collect, whatever the usage switch says, and never fail
// startup over it.
func hostingUsageInstancesFromEnv(allowed projects.Instances) (projects.Instances, error) {
	if enabled, _ := envBoolValue("EVS_HOSTING_USAGE_ENABLED"); !enabled || len(allowed) == 0 {
		return nil, nil
	}
	if workers, _ := envBoolValue("EVS_SANDBOX_APP_WORKERS_ENABLED"); !workers {
		logger.Warn("hosting: usage collection stays off because app workers are off on this gateway")
		return nil, nil
	}
	listed, err := projects.ParseInstances(os.Getenv("EVS_HOSTING_USAGE_INSTANCES"))
	if err != nil {
		return nil, errHostingUsageInstances
	}
	for id := range listed {
		if !allowed.Contains(id) {
			return nil, errors.New("EVS_HOSTING_USAGE_INSTANCES must be a subset of EVS_HOSTING_PROJECTS_INSTANCES")
		}
	}
	if canary := strings.TrimSpace(os.Getenv("EVS_SANDBOX_APPS_CANARY_TENANT")); canary != "" {
		if !listed.Contains(canary) {
			return nil, nil
		}
		return projects.Instances{canary: {}}, nil
	}
	return listed, nil
}

// provideHostingUsageCapability emits the usage key only for listed
// instances, so every other instance keeps the exact original response.
func provideHostingUsageCapability(r *capabilities.Registry, server *agents.Server, instances projects.Instances) {
	if len(instances) == 0 {
		return
	}
	r.ProvideFor("usage", []string{"usage"}, instances, func(_ context.Context, in capabilities.Input) (map[string]bool, error) {
		return map[string]bool{"usage": in.Enabled && in.Access.Read && server.HostingUsageEnabled(in.Tenant)}, nil
	})
}

// listenHostingUsage creates the ledger and lets it queue sandbox
// settlements as soon as the manager exists. A run settles only once the
// manager has its database, so call it before SetDB: boot recovery,
// workspace maintenance, the reaper and the health sweeper then cannot
// settle a run the ledger misses. Nothing drains the queue until
// installHostingUsage starts the worker. An empty set installs nothing.
func listenHostingUsage(manager *sandbox.SandboxManager, primary *sqlx.DB, instances projects.Instances) *usage.Ledger {
	if len(instances) == 0 || manager == nil || primary == nil {
		return nil
	}
	ledger := usage.New(primary, instances, nil, nil)
	sandbox.SetAllocationObserver(manager, ledger)
	return ledger
}

// installHostingUsage registers the listening ledger on every other writer
// that reports usage, gives it to the read API and starts its worker. It
// does nothing for an empty set. The returned stop cancels and joins the
// worker; call it after the sandbox and billing writers have shut down.
func installHostingUsage(
	ctx context.Context,
	server *agents.Server,
	app *sandboxapps.Service,
	ledger *usage.Ledger,
	accounts *sqlx.DB,
	prices *pricing.Cache,
	instances projects.Instances,
	report func(error),
) (func(context.Context) error, error) {
	if len(instances) == 0 {
		return nil, nil
	}
	if app == nil || app.Projects == nil || ledger == nil || prices == nil {
		return nil, errors.New("hosting usage requires Hosting projects, sandbox apps, the gateway database and the price book")
	}
	ledger.Attach(prices, app)
	// Observers first, so no controller can run before the ledger listens.
	app.Projects.Membership = append(app.Projects.Membership, ledger)
	app.Observers = append(app.Observers, ledger)
	server.SetHostingUsage(ledger, accounts)

	// The gateway context ends before shutdown drains the writers that post
	// proofs, so the worker outlives it until the shutdown phase stops it.
	workerCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ledger.Run(workerCtx, report)
	}()
	stop := sync.OnceValue(func() error {
		cancel()
		wg.Wait()
		return nil
	})
	return func(shutdown context.Context) error {
		return bounded(shutdown, stop)
	}, nil
}
