package serve

import (
	"context"
	"errors"
	"os"
	"strings"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	hostingsvc "github.com/everstacklabs/everstack/internal/api/grpc/hosting/v1"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	retentionsettings "github.com/everstacklabs/everstack/internal/retention/settings"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Websites in Hosting projects stay off unless EVS_HOSTING_PLACED_SITES_ENABLED
// is true, and then apply only to Hosting project instances (narrowed to the
// app canary when one is set), like push deploys. Upgrade every gateway that
// serves Sites writes before enabling it, since only upgraded gateways refuse
// API key and agent writes to a placed site.
func placedSitesInstancesFromEnv(instances projects.Instances) projects.Instances {
	if enabled, _ := envBoolValue("EVS_HOSTING_PLACED_SITES_ENABLED"); !enabled {
		return nil
	}
	if canary := strings.TrimSpace(os.Getenv("EVS_SANDBOX_APPS_CANARY_TENANT")); canary != "" {
		if !instances.Contains(canary) {
			return nil
		}
		return projects.Instances{canary: {}}
	}
	return instances
}

// placedSitesInstances is the set Websites placement applies to. With the
// switch on it is the projects list, as above. Instances that still have a
// placed Website stay in the set even with the switch off: a placed site
// keeps refusing API key and agent writes and stays visible in its project
// until the owner detaches it. To roll back, detach Websites first, then
// turn the switch off. An instance that never placed a Website gets exactly
// master. A failed read returns the switch set and the error to log.
func placedSitesInstances(ctx context.Context, db *sqlx.DB, instances projects.Instances) (projects.Instances, error) {
	on := placedSitesInstancesFromEnv(instances)
	if db == nil || len(instances) == 0 {
		return on, nil
	}
	var placed []string
	if err := db.SelectContext(ctx, &placed, `SELECT DISTINCT tenant_id FROM hosting_product_placements
 WHERE kind='site' AND tenant_id = ANY($1) ORDER BY tenant_id`, pq.Array(instances.IDs())); err != nil {
		return on, err
	}
	canary := strings.TrimSpace(os.Getenv("EVS_SANDBOX_APPS_CANARY_TENANT"))
	out := projects.Instances{}
	for id := range on {
		out[id] = struct{}{}
	}
	for _, id := range placed {
		if instances.Contains(id) && (canary == "" || id == canary) {
			out[id] = struct{}{}
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// placedSites is everything startup must supply. Platform is the
// authoritative membership and tenant registry pool, which can differ from
// the project store's cookie and device login database.
type placedSites struct {
	Agents    *agents.Server
	Sites     *hostingsvc.Server
	Ready     bool // the Sites server has storage and a database
	Instances projects.Instances
	Platform  *sqlx.DB
	Cipher    *encryption.CredentialCipher
	Retention func(context.Context) (bool, error)
}

var errPlacedSitesUnavailable = errors.New("hosting: placed Websites need Hosting projects, Sites storage, the platform database, a credential keyring and retention settings")

// wire installs the native Production check on the serving Sites instance
// and only then exposes Websites to project placement. On any error the
// project store keeps no product source, which is exactly the off state.
func (w placedSites) wire() error {
	if len(w.Instances) == 0 {
		return nil
	}
	store, canary := w.Agents.HostingProjectStore()
	if store == nil || w.Sites == nil || !w.Ready || w.Platform == nil || w.Cipher == nil || w.Retention == nil {
		return errPlacedSitesUnavailable
	}
	p, err := projects.NewProducts(projects.ProductConfig{
		Projects: store, CanaryTenant: canary, Accounts: w.Platform,
		Receipts:  &receipts.Store{DB: store.DB, Cipher: w.Cipher},
		Lookup:    placedSitesTenantConfig(w.Platform),
		Retention: w.Retention,
	})
	if err != nil {
		return err
	}
	store.Products = p
	if err := w.Sites.RegisterSitePlacements(p, w.Instances); err != nil {
		store.Products = nil
		return err
	}
	return nil
}

// placedSitesTenantConfig reads the managed registry row for an instance. The
// caller compares organization, workspace and status with the login.
func placedSitesTenantConfig(db *sqlx.DB) func(context.Context, string) (*tenant.Config, error) {
	return func(ctx context.Context, instance string) (*tenant.Config, error) {
		var tc tenant.Config
		err := db.GetContext(ctx, &tc, `SELECT instance_id,organization_id,workspace_id,status,paused_at,paused_reason,gateway_url,plan_tier
 FROM everstack.tenant_config WHERE instance_id=$1`, instance)
		if err != nil {
			return nil, err
		}
		return &tc, nil
	}
}

func retentionResolver(store *retentionsettings.Store) func(context.Context) (bool, error) {
	if store == nil {
		return nil
	}
	return store.Resolve
}
