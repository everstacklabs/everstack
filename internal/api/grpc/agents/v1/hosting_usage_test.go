package v1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/usage"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func usageRouter(t *testing.T, server *Server) *mux.Router {
	t.Helper()
	table := &HostingRoutes{}
	registerHostingUsage(table)
	routes := table.Freeze()
	require.Len(t, routes, 2)
	router := mux.NewRouter()
	var paths []string
	for _, route := range routes {
		require.Equal(t, "usage", route.Owner)
		require.Equal(t, "usage", route.Instances)
		require.Equal(t, AuthTenantVerified, route.Auth)
		require.Equal(t, "sandboxes.read", route.Permission)
		require.Equal(t, http.MethodGet, route.Method)
		paths = append(paths, route.Template)
		router.HandleFunc(route.Template, func(w http.ResponseWriter, r *http.Request) {
			route.Handle(server, w, r)
		}).Methods(route.Method)
	}
	require.ElementsMatch(t, []string{"/v1/hosting/usage", "/v1/hosting/projects/{project_id}/usage"}, paths)
	return router
}

func usageUser(t *testing.T, instance, org, role string) context.Context {
	t.Helper()
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), instance), "reader"))
	ctx = contextkeys.WithUserRole(ctx, role)
	d := entryaccess.Decision{UserID: "reader", InstanceID: instance, OrgID: org, Role: role,
		Known: true, Allowed: true, Mode: entryaccess.Enforce, Perms: access.Set{"sandboxes.read": {}}}
	if role == "owner" {
		d.Perms["sandboxes.write"] = struct{}{}
	}
	return entryaccess.WithDecision(ctx, d)
}

func getUsage(t *testing.T, handler http.Handler, ctx context.Context, path string, status int) string {
	t.Helper()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
	require.Equal(t, status, w.Code, "%s: %.300s", path, w.Body.String())
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	if status != 404 || json.Valid(w.Body.Bytes()) {
		require.Equal(t, "application/json", w.Header().Get("Content-Type"))
	}
	return w.Body.String()
}

func TestHostingUsageGatesAndDecisions(t *testing.T) {
	server := &Server{}
	router := usageRouter(t, server)
	ctx := usageUser(t, "one", "shared", "member")
	db := &sqlx.DB{} // Any storage access on a rejected request would panic.
	instances := projects.Instances{"one": {}, "two": {}}
	store := &projects.Store{DB: db, Instances: instances}
	app := &apps.Service{DB: db, Projects: store}
	for _, path := range []string{usagePath, "/v1/hosting/projects/p/usage"} {
		server.SetHostingUsage(nil, nil)
		require.False(t, server.HostingUsageEnabled("one"))
		getUsage(t, router, ctx, path, 404)
		server.SetHostingUsage(usage.New(db, projects.Instances{"one": {}}, nil, app.CanAccessMachine), db)
		server.sandboxApps = nil
		getUsage(t, router, ctx, path, 404)
		server.sandboxApps = app
		app.Projects = nil
		getUsage(t, router, ctx, path, 404)
		app.Projects = store
		app.CanaryTenant = "two"
		getUsage(t, router, ctx, path, 404)
		app.CanaryTenant = ""
		require.True(t, server.HostingUsageEnabled("one"))
		getUsage(t, router, usageUser(t, "two", "shared", "owner"), path, 404)
		getUsage(t, router, usageUser(t, "absent", "shared", "owner"), path, 404)
		getUsage(t, router, t.Context(), path, 401)
		getUsage(t, router, contextkeys.WithTenantID(t.Context(), "one"), path, 401)
		for _, bad := range []context.Context{
			contextkeys.WithAPIKeyID(ctx, "key"),
			contextkeys.WithAuthenticatedAPIKey(ctx, "one", "hash"),
			contextkeys.WithUserID(ctx, "other"),
			contextkeys.WithCloudUserID(ctx, "someone-else"),
			entryaccess.WithTarget(ctx, entryaccess.Target{InstanceID: "two"}),
			entryaccess.WithTarget(ctx, entryaccess.Target{InstanceID: "one", OrganizationID: "foreign"}),
		} {
			getUsage(t, router, bad, path, 403)
		}
		for _, change := range []func(*entryaccess.Decision){
			func(d *entryaccess.Decision) { d.Known = false },
			func(d *entryaccess.Decision) { d.Allowed = false },
			func(d *entryaccess.Decision) { d.Unavailable = true },
			func(d *entryaccess.Decision) { d.Mode = entryaccess.Off },
			func(d *entryaccess.Decision) { d.Perms = access.Set{"sandboxes.write": {}} },
			func(d *entryaccess.Decision) { d.InstanceID = "two" },
		} {
			d, _ := entryaccess.RequestDecision(ctx)
			change(&d)
			getUsage(t, router, entryaccess.WithDecision(ctx, d), path+"?invalid=1", 403)
		}
		for _, method := range []string{"POST", "PATCH", "PUT", "DELETE", "HEAD"} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequestWithContext(ctx, method, path, nil))
			require.Equal(t, 405, w.Code)
		}
		server.SetHostingUsage(usage.New(db, instances, nil, nil), db)
		getUsage(t, router, ctx, path, 404)
	}
}

func TestHostingUsageRequestValidation(t *testing.T) {
	const project = "/v1/hosting/projects/p/usage"
	db := &sqlx.DB{}
	ids := projects.Instances{"one": {}}
	server := &Server{sandboxApps: &apps.Service{Projects: &projects.Store{Instances: ids}}}
	server.SetHostingUsage(usage.New(db, ids, nil, server.sandboxApps.CanAccessMachine), db)
	router := usageRouter(t, server)
	ctx := usageUser(t, "one", "shared", "member")
	for _, q := range []string{
		"tenant_id=two", "project_id=p", "month=", "rows=", "rows=0", "rows=none&after=bad",
		"month=0000-01", "month=2026-1", "month=2026-13", "month=2026-12-01", "month=2025-05&month=2025-05",
		"environment_id=", "component_id=", "after=", "after=not-a-page", "component_id=%00", "component_id=%FF",
		"environment_id=e&environment%5fid=e", "component_id=a&component_id=b", "rows=none&rows=none",
		"month=%zz", "rows=none&&month=2026-12", "after=" + strings.Repeat("x", 1024),
	} {
		getUsage(t, router, ctx, project+"?"+q, 400)
	}
	for _, q := range []string{"rows=none", "month=2026-12", "component_id=match", "tenant_id=one", "after=x"} {
		getUsage(t, router, ctx, usagePath+"?"+q, 400)
	}
	getUsage(t, router, ctx, "/v1/hosting/projects/"+strings.Repeat("x", 2049)+"/usage", 400)
	for _, path := range []string{usagePath, project} {
		for _, size := range []int64{-1, 1} {
			req := httptest.NewRequestWithContext(ctx, "GET", path, strings.NewReader("x"))
			req.ContentLength = size
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, 400, w.Code)
		}
	}
}

func TestHostingUsagePagesBindReaderScopeAndVisibleRevision(t *testing.T) {
	ctx := usageUser(t, "one", "shared", "member")
	d, _ := entryaccess.RequestDecision(ctx)
	rights := projects.Access(ctx, "one")
	first := usageRequest{query: usage.Query{ProjectID: "p", Month: "2027-01"}}
	var all usage.Project
	all.Month = "2027-01"
	all.ProjectID = "p"
	for i := range 201 {
		n := fmt.Sprint(i)
		all.Rows = append(all.Rows, usage.Detail{EnvironmentID: "e", ComponentID: fmt.Sprintf("key-%04d", i),
			Kind: "app", Line: usage.Line{Metric: "compute", UsageMonth: all.Month, Quantity: &n}})
	}
	page := all
	require.NoError(t, pageUsage(&page, first, d, rights))
	require.Len(t, page.Rows, 100)
	require.NotNil(t, page.Next)
	require.Regexp(t, "^[a-f0-9]{64}$", page.Revision)
	token := *page.Next
	require.True(t, validUsageCursor(token))
	revision := page.Revision
	got := slices.Clone(page.Rows)
	req := first
	for _, n := range []int{100, 1} {
		req.after = *page.Next
		page = all
		require.NoError(t, pageUsage(&page, req, d, rights))
		require.Len(t, page.Rows, n)
		require.Equal(t, revision, page.Revision)
		got = append(got, page.Rows...)
	}
	require.Nil(t, page.Next)
	require.Equal(t, all.Rows, got)
	page = all
	overview := first
	overview.totalsOnly = true
	require.NoError(t, pageUsage(&page, overview, d, rights))
	require.Empty(t, page.Rows)
	require.Nil(t, page.Next)
	require.Equal(t, revision, page.Revision)

	req.after = token
	for _, alter := range []func(*usageRequest, *entryaccess.Decision, *projects.Permissions){
		func(r *usageRequest, _ *entryaccess.Decision, _ *projects.Permissions) { r.query.EnvironmentID = "e" },
		func(r *usageRequest, _ *entryaccess.Decision, _ *projects.Permissions) {
			r.query.ComponentID = "key-0001"
		},
		func(r *usageRequest, _ *entryaccess.Decision, _ *projects.Permissions) { r.query.Month = "2026-12" },
		func(r *usageRequest, _ *entryaccess.Decision, _ *projects.Permissions) { r.query.ProjectID = "other" },
		func(_ *usageRequest, d *entryaccess.Decision, _ *projects.Permissions) { d.InstanceID = "two" },
		func(_ *usageRequest, d *entryaccess.Decision, _ *projects.Permissions) { d.UserID = "other" },
		func(_ *usageRequest, d *entryaccess.Decision, _ *projects.Permissions) { d.MembershipID = "other" },
		func(_ *usageRequest, d *entryaccess.Decision, _ *projects.Permissions) {
			d.Perms = access.Set{"sandboxes.read": {}, "storage.read": {}}
		},
		func(_ *usageRequest, _ *entryaccess.Decision, p *projects.Permissions) { p.Production = true },
		func(r *usageRequest, _ *entryaccess.Decision, _ *projects.Permissions) {
			r.after = strings.Repeat("0", 64) + token[64:]
		},
		func(r *usageRequest, _ *entryaccess.Decision, _ *projects.Permissions) {
			r.after = usageCursor(req, d, rights, revision, usageBoundary(all.Rows[17]))
		},
	} {
		other, user, access := req, d, rights
		alter(&other, &user, &access)
		page = all
		require.ErrorIs(t, pageUsage(&page, other, user, access), projects.ErrInvalid)
	}
	page = all
	page.Rows = slices.Clone(all.Rows)
	page.Rows[len(page.Rows)-1].Quality = "partial"
	require.ErrorIs(t, pageUsage(&page, req, d, rights), errUsageChanged)
}

func TestHostingUsageStorageRequiresBothPermissions(t *testing.T) {
	now := time.Date(2027, time.January, 2, 0, 0, 0, 0, time.UTC)
	ctx := usageUser(t, "one", "shared", "member")
	d, _ := entryaccess.RequestDecision(ctx)
	reader := hostingUsageReader{}
	require.Empty(t, reader.allowances(ctx, "one", d, "2027-01", now))
	d.Perms = access.Set{"sandboxes.read": {}, "storage.read": {}}
	ctx = entryaccess.WithDecision(ctx, d)
	require.Empty(t, reader.allowances(ctx, "two", d, "2027-01", now))
	require.Empty(t, reader.allowances(ctx, "one", d, "2026-12", now))
	require.Empty(t, reader.allowances(contextkeys.WithUserRole(ctx, ""), "one", d, "2027-01", now))
	require.Empty(t, reader.allowances(contextkeys.WithUserRole(ctx, "invalid"), "one", d, "2027-01", now))
	got := reader.allowances(ctx, "one", d, "2027-01", now)
	capacity, capped := enterprise.ResolveEntitlements(ctx, nil).Limit(enterprise.UsageTypeStorageBytes)
	if !capped {
		require.Empty(t, got)
		return
	}
	n := fmt.Sprint(capacity)
	require.Equal(t, []usage.Allowance{{Scope: "instance", Metric: "storage", Unit: "byte", Quantity: &n}}, got)
}
