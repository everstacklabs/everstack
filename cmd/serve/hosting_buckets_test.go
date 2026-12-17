package serve

import (
	"net/http"
	"testing"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/storage"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const (
	bucketA = "8f0d6f7e-1c2b-4a5d-9e8f-0a1b2c3d4e5f"
	bucketB = "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
)

func TestHostingBucketsFromEnv(t *testing.T) {
	allowed := projects.Instances{bucketA: {}, bucketB: {}}
	for _, tc := range []struct {
		name, enabled, list, canary, workers string
		want                                 bucketRollout
		err                                  bool
	}{
		{name: "standby without app workers stays off", enabled: "true", list: bucketA, workers: "false"},
		{name: "unset is off"},
		{name: "off ignores the list", enabled: "false", list: bucketA},
		{name: "on with an empty list drains only", enabled: "true", want: bucketRollout{Enabled: true}},
		{name: "on with a list", enabled: "true", list: bucketA, want: bucketRollout{Enabled: true, Instances: projects.Instances{bucketA: {}}}},
		{name: "canary narrows", enabled: "true", list: bucketA + "," + bucketB, canary: bucketB, want: bucketRollout{Enabled: true, Instances: projects.Instances{bucketB: {}}}},
		{name: "canary outside the list drains only", enabled: "true", list: bucketA, canary: bucketB, want: bucketRollout{Enabled: true}},
		{name: "outside projects", enabled: "true", list: uuid.NewString(), err: true},
		{name: "uppercase", enabled: "true", list: "8F0D6F7E-1C2B-4A5D-9E8F-0A1B2C3D4E5F", err: true},
		{name: "wildcard", enabled: "true", list: "*", err: true},
		{name: "not a uuid", enabled: "true", list: "one", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVS_HOSTING_BUCKETS_ENABLED", tc.enabled)
			t.Setenv("EVS_HOSTING_BUCKETS_INSTANCES", tc.list)
			t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", tc.canary)
			workers := tc.workers
			if workers == "" {
				workers = "true"
			}
			t.Setenv("EVS_SANDBOX_APP_WORKERS_ENABLED", workers)
			got, err := hostingBucketsFromEnv(allowed)
			if tc.err {
				require.ErrorIs(t, err, errHostingBucketsInstances)
				require.Zero(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

// Switch off, nothing else matters: no engine, no worker, no dashboard and
// no shared limit, even with every dependency missing.
func TestHostingBucketsOffWiresNothing(t *testing.T) {
	server := agents.CreateServer()
	stop, err := hostingBuckets{Agents: server}.wire(t.Context())
	require.NoError(t, err)
	require.Nil(t, stop)
	require.Nil(t, server.HostingBuckets)

	// On, a missing dependency refuses startup rather than half wiring.
	_, err = hostingBuckets{Rollout: bucketRollout{Enabled: true}, Agents: server}.wire(t.Context())
	require.ErrorIs(t, err, errHostingBucketsUnavailable)
	require.Nil(t, server.HostingBuckets)
}

// A Hosting projects instance that is on neither the bucket list nor the
// Websites list gets exactly the base behaviour: the new paths are the
// router's plain 404 and the capability JSON has only the base keys, byte
// for byte.
func TestBucketsAndWebsitesOffAreMaster(t *testing.T) {
	h := hostingFixture(t)
	env := projectRoot + "/p/environments/e"
	bucket := env + "/buckets/b"
	routes := []struct{ method, path string }{
		{"POST", env + "/buckets"}, {"GET", bucket}, {"DELETE", bucket},
		{"GET", bucket + "/files"}, {"PUT", bucket + "/files"},
		{"GET", bucket + "/files/f"}, {"DELETE", bucket + "/files/f"},
		{"POST", env + "/placements/c/move"},
	}
	for _, caller := range hostingCallers {
		ctx := caller.context(t.Context(), "one")
		for _, route := range routes {
			body := ""
			if route.method != "GET" {
				body = "bad JSON"
			}
			got := h.call(t, ctx, route.method, route.path, body, 404, "Cookie", "session=unused", "Origin", "https://other.test")
			require.Equal(t, "404 page not found\n", got, caller.name+" "+route.method+" "+route.path)
		}
	}
	owner := hostingCallers[0]
	require.True(t, owner.read && owner.remove)
	got := h.call(t, owner.context(t.Context(), "one"), http.MethodGet, hostingRoot+"/capabilities", "", 200)
	require.Equal(t, `{"can_change_production":true,"can_delete":true,"can_place":true,"can_write":true,"enabled":true,"hosting_redesign":true,"show_prices":false}`+"\n", got)
}

// M2: a placed Website keeps its project placement (and the refusal of API
// key and agent writes) when the Websites switch is turned off, until the
// owner detaches it. Instances that never placed one stay on master.
func TestPlacedWebsitesStayWhenSwitchedOff(t *testing.T) {
	db := migratedpg.New(t, "placed_sites_sticky")
	store := &projects.Store{Instances: projects.Instances{bucketA: {}, bucketB: {}}, DB: db}
	p, err := store.Create(t.Context(), bucketA, "user", "shop", "Shop")
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `INSERT INTO hosting_product_placements
 (tenant_id,project_id,environment_id,component_id,slug,name,kind,resource_id,resource_created_at,placement_id)
 VALUES ($1,$2,$3,'site-1','site','Site','site',$4,now(),$5)`, bucketA, p.ID, p.ProductionID, uuid.New(), uuid.New())
	require.NoError(t, err)

	t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", "")
	t.Setenv("EVS_HOSTING_PLACED_SITES_ENABLED", "false")
	got, err := placedSitesInstances(t.Context(), db, store.Instances)
	require.NoError(t, err)
	require.Equal(t, projects.Instances{bucketA: {}}, got)

	// Outside the projects list or the canary, nothing sticks.
	got, err = placedSitesInstances(t.Context(), db, projects.Instances{bucketB: {}})
	require.NoError(t, err)
	require.Nil(t, got)
	t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", bucketB)
	got, err = placedSitesInstances(t.Context(), db, store.Instances)
	require.NoError(t, err)
	require.Nil(t, got)
	t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", "")

	// On, the whole projects list as before.
	t.Setenv("EVS_HOSTING_PLACED_SITES_ENABLED", "true")
	got, err = placedSitesInstances(t.Context(), db, store.Instances)
	require.NoError(t, err)
	require.Equal(t, store.Instances, got)

	// Detached, the instance is back on master.
	t.Setenv("EVS_HOSTING_PLACED_SITES_ENABLED", "false")
	_, err = db.ExecContext(t.Context(), `DELETE FROM hosting_product_placements`)
	require.NoError(t, err)
	got, err = placedSitesInstances(t.Context(), db, store.Instances)
	require.NoError(t, err)
	require.Nil(t, got)
}

// Every distinct writer pool is registered once, against the listed
// instances only.
func TestBucketQuotaRegistersEachPoolOnce(t *testing.T) {
	db := migratedpg.New(t, "bucket_quota_pools")
	lookup := placedSitesTenantConfig(db)
	_, err := registerBucketQuota(nil, projects.Instances{bucketA: {}}, lookup)
	require.ErrorIs(t, err, errHostingBucketsUnavailable)
	remove, err := registerBucketQuota([]*sqlx.DB{db, nil, db}, projects.Instances{bucketA: {}}, lookup)
	require.NoError(t, err)
	t.Cleanup(remove)
	require.True(t, storage.ManagedQuotaCovers(db, bucketA))
	require.False(t, storage.ManagedQuotaCovers(db, bucketB))
}
