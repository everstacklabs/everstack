package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agents "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	hostingsvc "github.com/everstacklabs/everstack/internal/api/grpc/hosting/v1"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/database/migrations/migratedpg"
	"github.com/everstacklabs/everstack/internal/hosting/buckets"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/receipts"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/everstacklabs/everstack/internal/storage/managed"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

type sitesHTTP struct {
	platform *sessionlivetest.Env
	db       *sqlx.DB
	store    *projects.Store
	cookie   string
	a, b     dashboardInstance
	second   projects.Project
	server   *httptest.Server
}

// newSitesHTTP wires placed Websites exactly as startup does, then serves the
// project routes through the real cookie, device and instance wrappers.
func newSitesHTTP(t *testing.T, enabled, withBuckets bool) *sitesHTTP {
	t.Helper()
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	t.Setenv("EVS_HOSTING_PROJECTS_ENABLED", "true")
	t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", "")
	h := &sitesHTTP{platform: sessionlivetest.NewPlatform(t), db: migratedpg.New(t, "placed_sites_http")}
	org := uuid.New()
	h.platform.AddOrgMembership(t, org, "owner")
	_, h.cookie = h.platform.LinkedSession(t, time.Hour)
	cipher, err := encryption.NewCredentialCipher("active", map[string]string{"active": strings.Repeat("s", 32)}, "", false)
	require.NoError(t, err)
	h.store = &projects.Store{DB: h.db, Accounts: h.platform.DB, Instances: projects.Instances{}}
	projects.RegisterBucketGuard(&h.store.Guards)
	projects.RegisterProductGuard(h.store)
	svc := &apps.Service{DB: h.db, Projects: h.store, Cipher: cipher}
	for _, instance := range []*dashboardInstance{&h.a, &h.b} {
		id, workspace := uuid.NewString(), uuid.NewString()
		slug := "shop-" + id[:8]
		host := slug + "-" + id[30:] + ".example.test"
		schema := "inst_" + strings.ReplaceAll(id, "-", "_")
		origin := "https://" + host
		h.platform.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url)
 VALUES ($1,$2,$3,'Shop',$4)`, workspace, org, slug, origin)
		h.platform.Exec(t, `INSERT INTO everstack.managed_instances
 (id,organization_id,workspace_id,slug,org_slug,region,status,version,gateway_url,backend_type,db_schema_name)
 VALUES ($1,$2,$3,$4,'org','eu','running','test',$5,'shared',$6)`, id, org, workspace, slug, origin, schema)
		h.platform.Exec(t, `INSERT INTO everstack.tenant_config
 (instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url,region,plan_tier,m2m_signing_key,api_key_hash_secret)
 VALUES ($1,$2,$3,$4,'org',$5,$6,'eu','pro','test-signing','test-hash')`, id, org, workspace, slug, schema, origin)
		h.store.Instances[id] = struct{}{}
		p, err := h.store.Create(t.Context(), id, h.platform.UserID.String(), "shop", "Shop")
		require.NoError(t, err)
		*instance = dashboardInstance{id: id, host: host, project: p}
	}
	h.second, err = h.store.Create(t.Context(), h.a.id, h.platform.UserID.String(), "second", "Second")
	require.NoError(t, err)
	t.Setenv("EVS_HOSTING_PROJECTS_INSTANCES", h.a.id+","+h.b.id)
	t.Setenv("EVS_HOSTING_PLACED_SITES_ENABLED", fmt.Sprint(enabled))

	s := agents.CreateServer()
	s.SetSandboxApps(svc)
	sites := hostingsvc.CreateServerWithDeps(t.Context(), h.db, nil, hostingsvc.Config{Bucket: "sites", BaseDomain: "example.test"})
	require.NoError(t, placedSites{Agents: s, Sites: sites, Ready: true, Instances: placedSitesInstancesFromEnv(h.store.Instances),
		Platform: h.platform.DB, Cipher: cipher, Retention: func(context.Context) (bool, error) { return false, nil }}.wire())
	require.Equal(t, enabled, h.store.Products != nil)
	table := &agents.HostingRoutes{}
	if withBuckets {
		cfg := buckets.DashboardConfig{
			Projects: h.store, Instances: h.store.Instances, Receipts: &receipts.Store{DB: h.db, Cipher: cipher},
			Lookup: placedSitesTenantConfig(h.platform.DB), Retention: func(context.Context) (bool, error) { return false, nil },
		}
		engine, err := buckets.New(buckets.Config{DB: h.db, Accounts: h.platform.DB, Private: true, Access: cfg.Access,
			Cell: managed.Cell{ID: "eu-one", Bucket: "private-test", Store: &dashboardCell{}}})
		require.NoError(t, err)
		registerTestBucketQuota(t, h.db, h.store.Instances, cfg.Lookup)
		s.HostingBuckets, err = buckets.NewDashboard(engine, cfg)
		require.NoError(t, err)
		s.RegisterHostingBucketCapabilities()
		agents.RegisterHostingBucketRoutes(table)
	}
	s.RegisterHostingProductCapabilities()
	registerHostingCapabilities(&s.HostingCapabilities)

	tokens, err := deviceauth.NewTokenManager([]byte(strings.Repeat("test", 8)), time.Hour)
	require.NoError(t, err)
	router := mux.NewRouter()
	for _, row := range agents.NewHostingRoutes().Freeze() {
		if row.Owner == "projects" {
			table.Add(row)
		}
	}
	for _, row := range table.Freeze() {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { row.Handle(s, w, r) })
		next := withRawDeviceTokenAuth(s.RequireVerifiedTenant(handler), tokens, h.platform.DB, h.platform.DB)
		router.Handle(row.Template, withRawInstancePermission(h.platform.DB, row.Template, row.Permission, next, h.store.Instances)).Methods(row.Method)
	}
	db := func() *sqlx.DB { return h.platform.DB }
	h.server = httptest.NewUnstartedServer(cookieSessionAuthMiddleware(db, db)(router))
	h.server.StartTLS()
	t.Cleanup(h.server.Close)
	return h
}

func (h *sitesHTTP) site(t *testing.T, instance, slug string) string {
	t.Helper()
	var id string
	require.NoError(t, h.db.Get(&id, `INSERT INTO sites (tenant_id,slug) VALUES ($1,$2) RETURNING id::text`, instance, slug))
	return id
}

func (h *sitesHTTP) call(t *testing.T, role, method, path, body string, status int) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, h.server.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Host = h.a.host
	req.AddCookie(&http.Cookie{Name: "everstack_session", Value: h.cookie})
	req.Header.Set("Origin", "https://"+req.Host)
	// Client tenant and role headers are never authority.
	req.Header.Set("X-Tenant-ID", h.b.id)
	req.Header.Set("X-User-Role", "owner")
	if method != "GET" {
		req.Header.Set("Content-Type", "application/json")
	}
	if role != "owner" {
		h.platform.Exec(t, `UPDATE everstack.organization_members SET role=$1 WHERE user_id=$2`, role, h.platform.UserID)
		defer h.platform.Exec(t, `UPDATE everstack.organization_members SET role='owner' WHERE user_id=$1`, h.platform.UserID)
	}
	resp, err := h.server.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equalf(t, status, resp.StatusCode, "%s %s: %.300s", method, path, content)
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	return string(content)
}

func envPath(p projects.Project) string {
	return "/v1/hosting/projects/" + p.ID + "/environments/" + p.ProductionID
}

const productKeys = "product_placements sites can_place_sites functions can_place_functions agents can_place_agents"

func TestHostingPlacedSitesHTTP(t *testing.T) {
	h := newSitesHTTP(t, true, false)
	var flags map[string]bool
	require.NoError(t, json.Unmarshal([]byte(h.call(t, "owner", "GET", "/v1/hosting/capabilities", "", 200)), &flags))
	want := map[string]bool{"product_placements": true, "sites": true, "can_place_sites": true}
	for _, key := range strings.Fields(productKeys) {
		require.Contains(t, flags, key)
		require.Equal(t, want[key], flags[key], key)
	}
	require.NoError(t, json.Unmarshal([]byte(h.call(t, "member", "GET", "/v1/hosting/capabilities", "", 200)), &flags))
	require.True(t, flags["sites"])
	require.False(t, flags["can_place_sites"])

	site := h.site(t, h.a.id, "landing")
	foreign := h.site(t, h.b.id, "foreign")
	unplaced := h.call(t, "owner", "GET", "/v1/hosting/unplaced?include=products", "", 200)
	require.JSONEq(t, fmt.Sprintf(`{"resources":[{"id":%q,"name":"landing","kind":"site","status":"active",
 "product":{"slug":"landing","status":"active","file_count":0,"total_bytes":0}}],"suggestions":[]}`, site), unplaced)
	require.NotContains(t, unplaced, foreign)
	require.JSONEq(t, `{"resources":[],"suggestions":[]}`, h.call(t, "owner", "GET", "/v1/hosting/unplaced", "", 200))

	place := func(id string, revision int64, request string) string {
		return fmt.Sprintf(`{"request_id":%q,"revision":%d,"site_id":%q,"slug":"web","name":"Web","automation_acknowledged":true}`, request, revision, id)
	}
	request := uuid.NewString()
	// Foreign targets and scopes look missing.
	h.call(t, "owner", "POST", envPath(h.a.project)+"/placements", place(foreign, 1, uuid.NewString()), 404)
	h.call(t, "owner", "POST", envPath(h.b.project)+"/placements", place(site, 1, uuid.NewString()), 404)
	h.call(t, "owner", "POST", "/v1/hosting/projects/"+h.a.project.ID+"/environments/"+h.second.ProductionID+"/placements", place(site, 1, uuid.NewString()), 404)
	// The body is exact.
	for _, bad := range []string{
		strings.Replace(place(site, 1, request), `true}`, `false}`, 1),
		strings.Replace(place(site, 1, request), `,"automation_acknowledged":true`, ``, 1),
		strings.Replace(place(site, 1, request), `}`, `,"kind":"site"}`, 1),
		strings.Replace(place(site, 1, request), `}`, `,"tenant_id":"x"}`, 1),
		strings.Replace(place(site, 1, request), `"slug":"web"`, `"slug":"web","slug":"other"`, 1),
		strings.Replace(place(site, 1, request), `"slug":"web"`, `"slug":"Web!"`, 1),
		place(site, 1, request) + "{}",
	} {
		h.call(t, "owner", "POST", envPath(h.a.project)+"/placements", bad, 400)
	}
	h.call(t, "member", "POST", envPath(h.a.project)+"/placements", place(site, 1, request), 403)

	var placed struct {
		ComponentID string `json:"component_id"`
		PlacementID string `json:"placement_id"`
		Kind        string `json:"kind"`
		Revision    int64  `json:"revision"`
	}
	out := h.call(t, "owner", "POST", envPath(h.a.project)+"/placements", place(site, 1, request), 200)
	require.NoError(t, json.Unmarshal([]byte(out), &placed))
	require.Equal(t, "site", placed.Kind)
	require.Equal(t, int64(2), placed.Revision)
	require.JSONEq(t, out, h.call(t, "owner", "POST", envPath(h.a.project)+"/placements", place(site, 1, request), 200), "a retry replays")

	env := h.call(t, "owner", "GET", "/v1/hosting/projects/shop/environments/production?include=products", "", 200)
	var view struct {
		Components []map[string]any `json:"components"`
		Activity   []map[string]any `json:"activity"`
		Links      []any            `json:"bucket_links"`
	}
	require.NoError(t, json.Unmarshal([]byte(env), &view))
	require.NotNil(t, view.Links)
	require.Len(t, view.Components, 1)
	c := view.Components[0]
	require.Equal(t, map[string]any{"id": placed.ComponentID, "slug": "web", "name": "Web", "kind": "site", "placement": "placed",
		"placement_id": placed.PlacementID, "product_id": site,
		"product": map[string]any{"slug": "landing", "status": "active", "file_count": float64(0), "total_bytes": float64(0)}}, c)
	require.Equal(t, "resource_added", view.Activity[0]["action"])
	require.Equal(t, "site", view.Activity[0]["resource_kind"])
	legacy := h.call(t, "owner", "GET", "/v1/hosting/projects/shop/environments/production", "", 200)
	require.NotContains(t, legacy, site)
	require.NotContains(t, legacy, `"site"`)
	dir := h.call(t, "owner", "GET", "/v1/hosting/projects?view=services&include=products", "", 200)
	require.JSONEq(t, fmt.Sprintf(`{"services":[{"project_id":%q,"project_slug":"shop","slug":"web","name":"Web","kind":"site","component_id":%q,"target_id":%q}]}`,
		h.a.project.ID, placed.ComponentID, site), dir)
	h.call(t, "owner", "GET", "/v1/hosting/unplaced?include=products&include=products", "", 400)
	h.call(t, "owner", "GET", "/v1/hosting/projects/shop/environments/production?include=buckets", "", 400)

	move := func(dest projects.Project, destRevision int64, request string) string {
		return fmt.Sprintf(`{"request_id":%q,"revision":2,"placement_id":%q,"destination_project_id":%q,"destination_environment_id":%q,"destination_revision":%d,"slug":"moved","name":"Moved"}`,
			request, placed.PlacementID, dest.ID, dest.ProductionID, destRevision)
	}
	movePath := envPath(h.a.project) + "/placements/" + placed.ComponentID + "/move"
	h.call(t, "owner", "POST", movePath, move(h.b.project, 1, uuid.NewString()), 404)
	h.call(t, "owner", "POST", envPath(h.b.project)+"/placements/"+placed.ComponentID+"/move", move(h.second, 1, uuid.NewString()), 404)
	h.call(t, "owner", "POST", movePath, move(h.second, 7, uuid.NewString()), 409)
	var moved struct {
		SourceRevision int64  `json:"source_revision"`
		Revision       int64  `json:"revision"`
		ComponentID    string `json:"component_id"`
		PlacementID    string `json:"placement_id"`
		Kind           string `json:"kind"`
	}
	require.NoError(t, json.Unmarshal([]byte(h.call(t, "admin", "POST", movePath, move(h.second, 1, uuid.NewString()), 200)), &moved))
	require.Equal(t, int64(3), moved.SourceRevision)
	require.Equal(t, int64(2), moved.Revision)
	require.Equal(t, "site", moved.Kind)
	require.NotEqual(t, placed.ComponentID, moved.ComponentID)
	env = h.call(t, "owner", "GET", "/v1/hosting/projects/second/environments/production?include=products", "", 200)
	require.Contains(t, env, `"slug":"moved"`)
	require.Contains(t, env, moved.PlacementID)
	placementID := moved.PlacementID

	detach := func(revision int64, placement string) string {
		return fmt.Sprintf(`{"revision":%d,"placement_id":%q}`, revision, placement)
	}
	componentPath := envPath(h.second) + "/placements/" + moved.ComponentID
	// Outside its own environment a placed site is not a placement, so a
	// detach answers exactly as it does for an id that never existed.
	stray := h.call(t, "owner", "DELETE", envPath(h.b.project)+"/placements/"+moved.ComponentID, detach(1, placementID), 404)
	require.Equal(t, stray, h.call(t, "owner", "DELETE", envPath(h.b.project)+"/placements/"+uuid.NewString(), detach(1, placementID), 404))
	h.call(t, "owner", "DELETE", envPath(h.b.project)+"/placements/"+moved.ComponentID, `{"revision":1}`, 404)
	// The stored component chooses detach. A body without the placement is invalid, not a legacy removal.
	h.call(t, "owner", "DELETE", componentPath, `{"revision":2}`, 400)
	h.call(t, "owner", "DELETE", componentPath, detach(2, uuid.NewString()), 404)
	h.call(t, "member", "DELETE", componentPath, detach(2, placementID), 403)
	h.call(t, "owner", "DELETE", componentPath, `{"revision":2,"placement_id":"`+placementID+`","extra":1}`, 400)
	project := h.call(t, "owner", "DELETE", componentPath, detach(2, placementID), 200)
	require.Contains(t, project, `"revision":3`)
	// A repeated detach finds nothing, like any stale placement.
	h.call(t, "owner", "DELETE", componentPath, detach(3, placementID), 404)
	require.Contains(t, h.call(t, "owner", "GET", "/v1/hosting/unplaced?include=products", "", 200), site)
}

// With the switch off every response matches the original contract.
func TestHostingPlacedSitesOff(t *testing.T) {
	h := newSitesHTTP(t, false, false)
	var flags map[string]bool
	require.NoError(t, json.Unmarshal([]byte(h.call(t, "owner", "GET", "/v1/hosting/capabilities", "", 200)), &flags))
	for _, key := range strings.Fields(productKeys) {
		require.Contains(t, flags, key)
		require.False(t, flags[key], key)
	}
	site := h.site(t, h.a.id, "landing")
	body := fmt.Sprintf(`{"request_id":%q,"revision":1,"site_id":%q,"slug":"web","name":"Web","automation_acknowledged":true}`, uuid.NewString(), site)
	h.call(t, "owner", "POST", envPath(h.a.project)+"/placements", body, 400)
	h.call(t, "owner", "POST", envPath(h.a.project)+"/placements/"+uuid.NewString()+"/move", `{}`, 404)
	h.call(t, "owner", "DELETE", envPath(h.a.project)+"/placements/"+uuid.NewString(), fmt.Sprintf(`{"revision":1,"placement_id":%q}`, uuid.NewString()), 400)
	h.call(t, "owner", "GET", "/v1/hosting/unplaced?include=products", "", 400)
	require.JSONEq(t, `{"resources":[],"suggestions":[]}`, h.call(t, "owner", "GET", "/v1/hosting/unplaced", "", 200))
}

// The owner organization reads buckets and Websites together. Each keeps its
// own visibility rule, and both views share one map, directory and history.
func TestHostingPlacedSitesWithBuckets(t *testing.T) {
	h := newSitesHTTP(t, true, true)
	var flags map[string]bool
	require.NoError(t, json.Unmarshal([]byte(h.call(t, "owner", "GET", "/v1/hosting/capabilities", "", 200)), &flags))
	require.True(t, flags["buckets"])
	require.True(t, flags["sites"])
	bucket := h.call(t, "owner", "POST", envPath(h.a.project)+"/buckets",
		fmt.Sprintf(`{"request_id":%q,"revision":1,"slug":"photos","name":"Photos"}`, uuid.NewString()), 201)
	var created buckets.Created
	require.NoError(t, json.Unmarshal([]byte(bucket), &created))
	site := h.site(t, h.a.id, "landing")
	h.call(t, "owner", "POST", envPath(h.a.project)+"/placements",
		fmt.Sprintf(`{"request_id":%q,"revision":2,"site_id":%q,"slug":"web","name":"Web","automation_acknowledged":true}`, uuid.NewString(), site), 200)

	var view struct {
		Components []struct {
			Kind, Placement, BucketID, ProductID string
		} `json:"components"`
		Activity []struct {
			ResourceKind string `json:"resource_kind"`
		} `json:"activity"`
	}
	env := h.call(t, "owner", "GET", "/v1/hosting/projects/shop/environments/production?include=products", "", 200)
	require.NoError(t, json.Unmarshal([]byte(env), &view))
	require.Len(t, view.Components, 2)
	kinds := map[string]bool{}
	for _, c := range view.Components {
		kinds[c.Kind] = c.Placement == "placed"
	}
	require.Equal(t, map[string]bool{"bucket": true, "site": true}, kinds)
	require.Contains(t, env, `"bucket_id":"`+created.BucketID+`"`)
	require.Contains(t, env, `"product_id":"`+site+`"`)
	require.Contains(t, env, `"usage":`)
	history := map[string]bool{}
	for _, a := range view.Activity {
		history[a.ResourceKind] = true
	}
	require.Equal(t, map[string]bool{"bucket": true, "site": true}, history)
	dir := h.call(t, "owner", "GET", "/v1/hosting/projects?view=services&include=products", "", 200)
	require.Contains(t, dir, `"kind":"bucket"`)
	require.Contains(t, dir, `"kind":"site"`)

}
