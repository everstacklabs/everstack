package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

const hostingRoot = "/v1/hosting"
const projectRoot = hostingRoot + "/projects"
const createProject = `{"slug":"new-shop","name":"New shop"}`

func TestHostingRoutePermissions(t *testing.T) {
	h := hostingFixture(t)
	for _, c := range hostingCallers {
		t.Run(c.name, func(t *testing.T) {
			pgscratch.MustExec(t, h.store.DB, "DELETE FROM hosting_projects")
			p := h.create(t, "one")
			ctx := c.context(t.Context(), "one")
			read := wantAccess(c.read, 200)
			write := wantAccess(c.write, 200)
			capabilities := h.call(t, ctx, "GET", hostingRoot+"/capabilities", "", read)
			if c.read {
				require.JSONEq(t, fmt.Sprintf(`{"hosting_redesign":true,"enabled":true,"can_write":%t,"can_place":%t,"can_change_production":%t,"can_delete":%t,"show_prices":false,`+
					`"product_placements":false,"sites":false,"can_place_sites":false,"functions":false,"can_place_functions":false,"agents":false,"can_place_agents":false}`,
					c.write, c.production, c.production, c.remove), capabilities)
			}
			list := h.call(t, ctx, "GET", projectRoot, "", read)
			directory := h.call(t, ctx, "GET", projectRoot+"?view=services", "", read)
			inventory := h.call(t, ctx, "GET", hostingRoot+"/unplaced", "", read)
			env := h.call(t, ctx, "GET", projectRoot+"/shop-one/environments/production", "", read)
			if c.read {
				require.Contains(t, list, p.ID)
				require.JSONEq(t, `{"services":[]}`, directory)
				require.Contains(t, inventory, "one-main")
				require.Contains(t, env, p.ProductionID)
			}
			h.call(t, ctx, "POST", projectRoot, createProject, write)
			path := projectRoot + "/" + p.ID
			updated := h.call(t, ctx, "PATCH", path, `{"name":"Renamed","revision":1}`, write)
			placements := path + "/environments/" + p.ProductionID + "/placements"
			placed := h.call(t, ctx, "POST", placements, `{"name":"Web","slug":"web","sandbox_id":"one-main","revision":2}`, wantAccess(c.production, 200))
			id := "absent"
			if c.write {
				require.Contains(t, updated, `"revision":2`)
			}
			if c.production {
				var v projects.Placed
				require.NoError(t, json.Unmarshal([]byte(placed), &v))
				require.Equal(t, int64(3), v.Revision)
				require.NotEmpty(t, v.ComponentID)
				id = v.ComponentID
			}
			h.call(t, ctx, "DELETE", placements+"/"+id, `{"revision":3}`, wantAccess(c.production, 200))
			h.call(t, ctx, "DELETE", path, `{"revision":4}`, wantAccess(c.remove, 204))
		})
	}
}

func TestHostingTenantBoundaries(t *testing.T) {
	h := hostingFixture(t)
	p := map[string]projects.Project{}
	v := map[string]projects.Placed{}
	databases := map[string]string{}
	for _, tenant := range []string{"one", "two"} {
		p[tenant] = h.create(t, tenant)
		v[tenant] = h.place(t, tenant, p[tenant])
		var id string
		require.NoError(t, h.store.DB.Get(&id, `SELECT id FROM sandbox_app_services WHERE tenant_id=$1`, tenant))
		databases[tenant] = id
	}
	for tenant, other := range map[string]string{"one": "two", "two": "one"} {
		ctx := hostingCallers[0].context(t.Context(), tenant)
		own, foreign := p[tenant], p[other]
		list := h.call(t, ctx, "GET", projectRoot, "", 200)
		directory := h.call(t, ctx, "GET", projectRoot+"?view=services", "", 200)
		require.Contains(t, directory, own.ID)
		require.Contains(t, directory, tenant+"-main")
		require.NotContains(t, directory, foreign.ID)
		require.NotContains(t, directory, other+"-main")
		require.NotContains(t, directory, tenant+"-spare")
		inventory := h.call(t, ctx, "GET", hostingRoot+"/unplaced", "", 200)
		require.NotContains(t, list, foreign.ID)
		require.NotContains(t, inventory, other+"-spare")
		require.NotContains(t, inventory, databases[other])
		require.Contains(t, inventory, databases[tenant])
		compare := func(method, path, body, id string) {
			t.Helper()
			foreign := h.call(t, ctx, method, strings.ReplaceAll(path, "#", id), strings.ReplaceAll(body, "#", id), 404)
			absent := h.call(t, ctx, method, strings.ReplaceAll(path, "#", "absent"), strings.ReplaceAll(body, "#", "absent"), 404)
			require.Equal(t, absent, foreign)
		}
		compare("GET", projectRoot+"/#/environments/production", "", foreign.Slug)
		compare("PATCH", projectRoot+"/#", `{"revision":2,"name":"Changed"}`, foreign.ID)
		compare("DELETE", projectRoot+"/#", `{"revision":2}`, foreign.ID)
		ownPath := projectRoot + "/" + own.ID + "/environments/" + own.ProductionID + "/placements"
		place := `{"revision":2,"slug":"app","name":"App","sandbox_id":"` + tenant + `-spare"}`
		compare("POST", projectRoot+"/#/environments/"+foreign.ProductionID+"/placements", place, foreign.ID)
		compare("POST", projectRoot+"/"+own.ID+"/environments/#/placements", place, foreign.ProductionID)
		compare("POST", ownPath, `{"revision":2,"slug":"app","name":"App","sandbox_id":"#"}`, other+"-spare")
		compare("POST", ownPath, `{"revision":2,"slug":"db","name":"DB","service_id":"#"}`, databases[other])
		compare("POST", ownPath, `{"revision":2,"component_id":"#","sandbox_id":"`+tenant+`-spare"}`, v[other].ComponentID)
		compare("DELETE", ownPath+"/#", `{"revision":2}`, v[other].ComponentID)
		compare("DELETE", projectRoot+"/"+own.ID+"/environments/#/placements/"+v[tenant].ComponentID, `{"revision":2}`, foreign.ProductionID)
		compare("DELETE", projectRoot+"/#/environments/"+foreign.ProductionID+"/placements/"+v[other].ComponentID, `{"revision":2}`, foreign.ID)
		for _, op := range appWrites {
			compare(op.method, "/v1/sandbox/instances/#/app"+op.suffix, op.body, other+"-main")
		}
		h.call(t, ctx, "POST", projectRoot, createProject, 200)
		_, err := h.store.DB.Exec("DELETE FROM hosting_placements WHERE tenant_id=$1 AND component_id=$2", tenant, v[tenant].ComponentID)
		require.NoError(t, err)
		result := h.call(t, ctx, "POST", ownPath, `{"revision":2,"component_id":"`+v[tenant].ComponentID+`","sandbox_id":"`+tenant+`-spare"}`, 200)
		require.Contains(t, result, v[tenant].ComponentID)
	}
}

func TestHostingInputAndCookieProtection(t *testing.T) {
	h := hostingFixture(t)
	ctx := hostingCallers[0].context(t.Context(), "one")
	h.call(t, contextkeys.WithTenantID(t.Context(), "one"), "GET", projectRoot, "", 401)
	for _, body := range []string{`{"slug":"app","name":"Web","tenant_id":"two"}`, createProject + `{}`, createProject + strings.Repeat(" ", 4096),
		`{"name":"` + strings.Repeat("x", 97) + `","slug":"app"}`, `{"slug":"web/../app","name":"Web"}`, `null`} {
		h.call(t, ctx, "POST", projectRoot, body, 400)
	}
	for _, query := range []string{"?tenant_id=two", "?after=aa&after=bb", "?after=" + strings.Repeat("a", 1025),
		"?view=", "?view=services&tenant_id=two", "?view=services&after=aa", "?view=services&view=services",
		"?view=services&after=aa/bb&after=cc/dd", "?view=services&term=web"} {
		h.call(t, ctx, "GET", projectRoot+query, "", 400)
	}
	h.call(t, ctx, "GET", hostingRoot+"/unplaced?view=services", "", 400)
	for _, headers := range [][]string{{"Origin", "https://other.example.com"}, {"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "same-site"}} {
		h.call(t, ctx, "POST", projectRoot, createProject, 403, append(headers, "Cookie", "session=test")...)
	}
	h.call(t, ctx, "POST", projectRoot, createProject, 415, "Cookie", "session=test", "Content-Type", "text/plain")
	h.call(t, ctx, "POST", projectRoot, createProject, 200, "Cookie", "session=test", "Origin", "https://example.com")
	h.call(t, ctx, "POST", projectRoot, createProject, 409)
	h.apps.CanaryTenant = "two"
	for _, off := range []string{"canary", "disabled"} {
		if off == "disabled" {
			h.apps.CanaryTenant = ""
			h.apps.Projects = nil
		}
		require.JSONEq(t, disabledHosting,
			h.call(t, ctx, "GET", hostingRoot+"/capabilities", "", 200))
		h.call(t, ctx, "GET", projectRoot, "", 404)
		h.call(t, ctx, "GET", projectRoot+"?view=services", "", 404)
		h.call(t, ctx, "POST", projectRoot, createProject, 404)
	}
}

func TestHostingProjectPageSlugs(t *testing.T) {
	h := hostingFixture(t)
	ctx := hostingCallers[2].context(t.Context(), "one")
	create := func(name, want string) projects.Project {
		t.Helper()
		var p projects.Project
		require.NoError(t, json.Unmarshal([]byte(h.call(t, ctx, "POST", projectRoot, fmt.Sprintf(`{"name":%q}`, name), 200)), &p))
		require.Equal(t, want, p.Slug)
		return p
	}
	for _, slug := range []string{"apps", "databases"} {
		h.call(t, ctx, "POST", projectRoot, fmt.Sprintf(`{"name":"Other","slug":%q}`, slug), 400)
		p := create(strings.ToUpper(slug), slug+"-2")
		create(slug, slug+"-3")
		path := projectRoot + "/" + p.ID
		h.call(t, ctx, "PATCH", path, fmt.Sprintf(`{"name":"Other","revision":1,"slug":%q}`, slug), 400)
		// A legacy project that already collides is repaired on rename.
		_, err := h.store.DB.Exec(`UPDATE hosting_projects SET slug=$1 WHERE tenant_id='one' AND id=$2`, slug, p.ID)
		require.NoError(t, err)
		raw := h.call(t, ctx, "PATCH", path, fmt.Sprintf(`{"name":%q,"revision":1}`, slug), 200)
		require.NoError(t, json.Unmarshal([]byte(raw), &p))
		require.Equal(t, slug+"-2", p.Slug)
	}
	p := create("My shop", "my-shop")
	create("My Shop", "my-shop-2")
	raw := h.call(t, ctx, "PATCH", projectRoot+"/"+p.ID, `{"name":"Apps","revision":1}`, 200)
	require.NoError(t, json.Unmarshal([]byte(raw), &p))
	require.Equal(t, "my-shop", p.Slug)
}
