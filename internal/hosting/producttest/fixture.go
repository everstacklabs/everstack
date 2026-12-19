// Package producttest builds disposable gateway and platform databases for
// placement tests, including two instances in the same organization.
package producttest

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type Fixture struct {
	*projects.Store
	Platform                                  *sessionlivetest.Env
	Config                                    projects.ProductConfig
	Org, Instance, Sibling, Upstream, Session string
	Owner                                     context.Context
	Blocked                                   atomic.Bool
	// Down makes the product access lookup fail, as an outage does.
	Down atomic.Bool
}

func New(t *testing.T) *Fixture {
	t.Helper()
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	f := &Fixture{Platform: sessionlivetest.NewPlatform(t), Org: uuid.NewString(), Instance: uuid.NewString(), Sibling: uuid.NewString()}
	f.Platform.AddOrgMembership(t, uuid.MustParse(f.Org), "owner")
	var token string
	f.Upstream, token = f.Platform.LinkedSession(t, time.Hour)
	require.NoError(t, f.Platform.DB.Get(&f.Session, `SELECT id::text FROM everstack.sessions WHERE token=$1`, token))
	ids := projects.Instances{f.Instance: {}, f.Sibling: {}}
	for id := range ids {
		workspace, slug := uuid.NewString(), "shop-"+id[:8]
		origin := "https://" + slug + ".example.test"
		f.Platform.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url)
 VALUES ($1,$2,$3,'Shop',$4)`, workspace, f.Org, slug, origin)
		f.Platform.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url,plan_tier)
 VALUES ($1,$2,$3,$4,'org',$5,$6,'pro')`, id, f.Org, workspace, slug, "tenant_"+strings.ReplaceAll(id, "-", "_"), origin)
	}
	f.Store = &projects.Store{DB: migratedpg.New(t, "placed_products"), Accounts: f.Platform.DB, Instances: ids}
	projects.RegisterBucketGuard(&f.Guards)
	projects.RegisterProductGuard(f.Store)
	cipher, err := encryption.NewCredentialCipher("test", map[string]string{"test": strings.Repeat("a", 32)}, "", false)
	require.NoError(t, err)
	f.Config = projects.ProductConfig{
		Projects: f.Store, Accounts: f.Platform.DB, Receipts: &receipts.Store{DB: f.DB, Cipher: cipher},
		Lookup: func(ctx context.Context, id string) (*tenant.Config, error) {
			var tc tenant.Config
			err := f.Platform.DB.GetContext(ctx, &tc, `SELECT instance_id,organization_id,workspace_id,status,paused_at,paused_reason,gateway_url,plan_tier
 FROM everstack.tenant_config WHERE instance_id=$1`, id)
			return &tc, err
		},
		Retention: func(context.Context) (bool, error) {
			if f.Down.Load() {
				return false, errors.New("retention lookup failed")
			}
			return f.Blocked.Load(), nil
		},
	}
	f.Products, err = projects.NewProducts(f.Config)
	require.NoError(t, err)
	f.Owner = f.Login(t, f.Instance)
	return f
}

func (f *Fixture) Login(t *testing.T, instance string) context.Context {
	t.Helper()
	d := entryaccess.DecideMembership(t.Context(), f.Platform.DB, f.Platform.UserID.String(), entryaccess.Target{InstanceID: instance, OrganizationID: f.Org})
	require.True(t, d.VerifiedFor(instance))
	d.MembershipID = "" // ordinary dashboard entry decisions omit this
	return sessionlive.WithVerifiedID(projects.WithLoginDecision(t.Context(), d), f.Session)
}

func Restrict(t *testing.T, ctx context.Context, role string, without ...string) context.Context {
	t.Helper()
	d, ok := entryaccess.RequestDecision(ctx)
	require.True(t, ok)
	d.Role = role
	d.Perms = maps.Clone(d.Perms)
	for _, perm := range without {
		delete(d.Perms, perm)
	}
	return entryaccess.WithDecision(ctx, d)
}

func (f *Fixture) Project(t *testing.T, instance, slug string) projects.ComponentScope {
	t.Helper()
	p, err := f.Create(t.Context(), instance, f.Platform.UserID.String(), slug, slug)
	require.NoError(t, err)
	return projects.ComponentScope{Tenant: instance, Project: p.ID, Environment: p.ProductionID}
}

func (f *Fixture) Site(t *testing.T, instance, slug string) string {
	t.Helper()
	var id string
	require.NoError(t, f.DB.Get(&id, `INSERT INTO sites (tenant_id,slug) VALUES ($1,$2) RETURNING id::text`, instance, slug))
	return id
}

func Placement(id string) projects.ProductPlacement {
	return projects.ProductPlacement{Kind: "site", ResourceID: id, RequestID: uuid.NewString(), Name: "Website", Slug: "website", Revision: 1, AutomationAcknowledged: true}
}

func Move(placement string, dest projects.ComponentScope) projects.ProductMove {
	return projects.ProductMove{PlacementID: placement, RequestID: uuid.NewString(), Revision: 2, DestinationProjectID: dest.Project,
		DestinationEnvironmentID: dest.Environment, DestinationRevision: 1, Slug: "moved", Name: "Moved"}
}
