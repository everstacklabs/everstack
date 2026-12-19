package serve

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	sandboxapps "github.com/everstacklabs/everstack/internal/sandbox/apps"
)

const hostingScopesShutdownTimeout = 5 * time.Second

var errHostingScopesInstances = errors.New("EVS_HOSTING_SCOPES_ENABLED requires a non-empty EVS_HOSTING_SCOPES_INSTANCES of explicit comma-separated instance IDs")

// hostingScopesInstancesFromEnv returns the exact scopes set: the scopes
// allowlist, which must sit inside the projects allowlist, narrowed to the
// app canary when one is configured. Off, or projects off, returns nil.
//
// The reconciler and rollup are background work, so they run only where
// app workers run, as usage collection does. Standby and recovery gateways
// keep app workers off and never fail startup over this switch.
func hostingScopesInstancesFromEnv(allowed projects.Instances) (projects.Instances, error) {
	if enabled, _ := envBoolValue("EVS_HOSTING_SCOPES_ENABLED"); !enabled || len(allowed) == 0 {
		return nil, nil
	}
	if workers, _ := envBoolValue("EVS_SANDBOX_APP_WORKERS_ENABLED"); !workers {
		logger.Warn("hosting: scoped reads stay off because app workers are off on this gateway")
		return nil, nil
	}
	listed, err := projects.ParseInstances(os.Getenv("EVS_HOSTING_SCOPES_INSTANCES"))
	if err != nil {
		return nil, errHostingScopesInstances
	}
	for id := range listed {
		if !allowed.Contains(id) {
			return nil, errors.New("EVS_HOSTING_SCOPES_INSTANCES must be a subset of EVS_HOSTING_PROJECTS_INSTANCES")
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

var (
	errHostingDeploymentsInstances = errors.New("EVS_HOSTING_DEPLOYMENTS_NAV_ENABLED requires a non-empty EVS_HOSTING_DEPLOYMENTS_NAV_INSTANCES of explicit comma-separated instance IDs")
	errHostingDeploymentsPages     = errors.New("EVS_HOSTING_DEPLOYMENTS_PAGES_ENABLED requires a non-empty EVS_HOSTING_DEPLOYMENTS_PAGES_INSTANCES of explicit comma-separated instance IDs")
	errHostingPersonalInstances    = errors.New("EVS_HOSTING_DEPLOYMENTS_PERSONAL_ENABLED requires a non-empty EVS_HOSTING_DEPLOYMENTS_PERSONAL_INSTANCES of explicit comma-separated instance IDs")
)

// hostingDeployments is the Deployments nav set, a subset of the scopes set,
// and whether its Needs you rules order the entry instead of running in
// shadow. pages is the project and thing pages set and personal the server
// Pinned and Recent set, each a subset of the nav set. Off, or scopes off
// for this gateway, all are empty and every instance keeps master's console.
type hostingDeployments struct {
	instances projects.Instances
	rulesLive bool
	pages     projects.Instances
	// Off, the console keeps Pinned and Recent in browser storage.
	personal projects.Instances
}

func hostingDeploymentsFromEnv(scoped projects.Instances) (hostingDeployments, error) {
	if enabled, _ := envBoolValue("EVS_HOSTING_DEPLOYMENTS_NAV_ENABLED"); !enabled || len(scoped) == 0 {
		return hostingDeployments{}, nil
	}
	listed, err := projects.ParseInstances(os.Getenv("EVS_HOSTING_DEPLOYMENTS_NAV_INSTANCES"))
	if err != nil {
		return hostingDeployments{}, errHostingDeploymentsInstances
	}
	// Helm requires the list inside the scopes list. Here an id outside the
	// effective scopes set (the app canary narrows it) keeps master's console.
	set := projects.Instances{}
	for id := range listed {
		if scoped.Contains(id) {
			set[id] = struct{}{}
		}
	}
	live, _ := envBoolValue("EVS_HOSTING_DEPLOYMENTS_RULES_LIVE")
	if len(set) == 0 {
		return hostingDeployments{}, nil
	}
	// Both hang off the nav set and neither needs the other.
	pages, err := hostingNavSubset(set, "EVS_HOSTING_DEPLOYMENTS_PAGES", errHostingDeploymentsPages)
	if err != nil {
		return hostingDeployments{}, err
	}
	personal, err := hostingNavSubset(set, "EVS_HOSTING_DEPLOYMENTS_PERSONAL", errHostingPersonalInstances)
	if err != nil {
		return hostingDeployments{}, err
	}
	return hostingDeployments{instances: set, rulesLive: live, pages: pages, personal: personal}, nil
}

// hostingNavSubset is the set of one switch that follows the nav: <name>_ENABLED
// with the exact list <name>_INSTANCES. Helm requires that list inside the nav
// list; here an id outside the effective nav set keeps the nav without the
// feature, exactly as an id outside scopes keeps master's console.
func hostingNavSubset(nav projects.Instances, name string, refused error) (projects.Instances, error) {
	if enabled, _ := envBoolValue(name + "_ENABLED"); !enabled || len(nav) == 0 {
		return nil, nil
	}
	listed, err := projects.ParseInstances(os.Getenv(name + "_INSTANCES"))
	if err != nil {
		return nil, refused
	}
	set := projects.Instances{}
	for id := range listed {
		if nav.Contains(id) {
			set[id] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil, nil
	}
	return set, nil
}

// installHostingScopes gives the resolver to the route and starts the
// reconciler and rollup worker for a non-empty set. With an empty set the
// route is not registered and nothing is installed, but where app workers
// run the worker still sweeps history past retention, because the triggers
// record it on every install. The returned stop cancels and joins the worker.
func installHostingScopes(ctx context.Context, server *agents.Server, app *sandboxapps.Service, instances projects.Instances, deployments hostingDeployments) (func(context.Context) error, error) {
	var service *scopes.Service
	switch {
	case len(instances) > 0:
		if app == nil || app.Projects == nil || app.Projects.DB == nil {
			return nil, errors.New("hosting scoped reads require Hosting projects and the gateway database")
		}
		service = scopes.New(app.Projects.DB, instances, app.Projects)
		service.EnableDeployments(deployments.instances, deployments.rulesLive)
		service.EnablePages(deployments.pages)
		service.EnablePersonal(deployments.personal)
		service.SetMachines(app)
		server.SetHostingScopes(service)
		if key := hostingScopeTokenKey(apikeylib.GetSecret()); key != nil {
			server.SetHostingScopeTokenKey(key)
		} else {
			logger.Warn("hosting: EVS_API_KEY_HASH_SECRET is not an independent secret of at least 32 bytes; scoped log page tokens use a per-process key and do not carry across gateway replicas")
		}
	case app != nil && app.DB != nil:
		if workers, _ := envBoolValue("EVS_SANDBOX_APP_WORKERS_ENABLED"); !workers {
			return nil, nil
		}
		service = scopes.New(app.DB, nil, nil)
	default:
		return nil, nil
	}
	workerCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		service.Run(workerCtx)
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

// hostingScopeTokenKey is the key scoped log page and resume tokens are
// signed with, derived from the API key hash secret as the public preview
// key is (publicPreviewSigningKey): purpose-bound, so it never doubles as
// that secret, and never derived from a placeholder or short value. nil
// leaves the gateway's per-process random key in place.
func hostingScopeTokenKey(hashSecret string) []byte {
	if weakPreviewSecret(hashSecret) {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(hashSecret))
	mac.Write([]byte("everstack/hosting-scope-token/v1"))
	return mac.Sum(nil)
}
