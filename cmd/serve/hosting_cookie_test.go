package serve

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/google/uuid"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestHostingCookieInstance(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	t.Setenv("EVS_HOSTING_PROJECTS_ENABLED", "true")
	platform := sessionlivetest.NewPlatform(t)
	org, workspace, instance := uuid.New(), uuid.New(), uuid.New()
	platform.AddOrgMembership(t, org, "owner")
	host := "shop-" + instance.String()[30:] + ".example.test"
	origin := "https://" + host
	platform.Exec(t, `INSERT INTO everstack.workspaces(id,organization_id,slug,name,gateway_url)
 VALUES($1,$2,'shop','Shop',$3)`, workspace, org, origin)
	platform.Exec(t, `INSERT INTO everstack.managed_instances(id,organization_id,workspace_id,slug,gateway_url,version)
 VALUES($1,$2,$3,'shop',$4,'test')`, instance, org, workspace, origin)
	platform.Exec(t, `INSERT INTO everstack.tenant_config(instance_id,organization_id,workspace_id,slug,org_slug,schema_name,gateway_url)
 VALUES($1,$2,$3,'shop','org',$4,$5)`, instance, org, workspace, "tenant_"+instance.String()[:8], origin)
	token := platform.LegacySession(t)
	h := hostingFixture(t)
	t.Setenv("EVS_HOSTING_PROJECTS_INSTANCES", instance.String())
	db := func() *sqlx.DB { return platform.DB }
	router := cookieSessionAuthMiddleware(db, db)(h.Handler)
	request := func(method, path, source, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "everstack_session", Value: token})
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", source)
		req.Header.Set("X-Tenant-ID", "one")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())
		if !strings.HasSuffix(path, "/access") {
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		}
		return rec.Body.String()
	}
	post := func(path, source, body string, status int) string {
		t.Helper()
		return request("POST", path, source, body, status)
	}
	caps := func() string {
		t.Helper()
		return request("GET", hostingRoot+"/capabilities", origin, "", 200)
	}
	// A forged X-Tenant-ID pointing at a listed tenant cannot opt in.
	require.JSONEq(t, disabledHosting, caps())
	post(projectRoot, origin, createProject, 404)
	clear(h.store.Instances)
	h.store.Instances[instance.String()] = struct{}{}
	require.Contains(t, caps(), `"hosting_redesign":true`)
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "off")
	require.JSONEq(t, disabledHosting, caps())
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	const sibling = "https://guest.example.test"
	post(projectRoot, sibling, createProject, 403)
	var p projects.Project
	require.NoError(t, json.Unmarshal([]byte(post(projectRoot, origin, createProject, 200)), &p))
	_, err := h.store.Environment(t.Context(), "one", p.Slug, "production")
	require.ErrorIs(t, err, projects.ErrNotFound)
	env, err := h.store.Environment(t.Context(), instance.String(), p.Slug, "production")
	require.NoError(t, err)
	require.Equal(t, p, env.Project)
	_, err = h.store.DB.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,desired_state,config)
 VALUES ('shop-web','shop-web',$1::text,$1,'firecracker-agent','image','running','running',
 jsonb_build_object('tenant_id',$1::text,'session_id','shop-web'))`, instance.String())
	require.NoError(t, err)
	post(projectRoot+"/"+p.ID+"/environments/"+p.ProductionID+"/placements", origin,
		`{"revision":1,"slug":"web","name":"Web","sandbox_id":"shop-web"}`, 200)
	const path = "/v1/sandbox/instances/shop-web/app"
	const body = `{"public":true,"port":3000}`
	post(path, sibling, body, 403)
	post(path, origin, body, 200)

	// The generated REST adapter also receives ambient session cookies.
	// Without a managed guest, an admitted request reaches Unimplemented.
	gw := runtime.NewServeMux()
	require.NoError(t, h.server.RegisterGateway(t.Context(), gw, "", nil))
	router = cookieSessionAuthMiddleware(db, db)(gw)
	const settings = "/v1/sandbox/instances/shop-web/access"
	const change = `{"op":"desktop/enable"}`
	post(settings, sibling, change, http.StatusForbidden)
	post(settings, origin, change, http.StatusNotImplemented)
	post(settings, sibling, `{"op":"tailscale/status"}`, http.StatusNotImplemented)
	_, err = h.store.DB.Exec(`DELETE FROM hosting_placements WHERE tenant_id=$1 AND sandbox_id='shop-web'`, instance.String())
	require.NoError(t, err)
	post(settings, sibling, change, http.StatusNotImplemented)
}
