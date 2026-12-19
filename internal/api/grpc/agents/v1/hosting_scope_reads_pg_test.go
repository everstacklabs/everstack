package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/producttest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	"github.com/everstacklabs/everstack/internal/hosting/usage"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory/logtest"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

// scopeHTTP is one gateway with two instances of one organization (a, b),
// each with a project "shop" holding a placed machine "web"; a also has a
// private machine "secret". The session, membership and retention checks
// run against a real platform database; logs are read from ClickHouse.
type scopeHTTP struct {
	pf             *producttest.Fixture
	server         *Server
	router         *mux.Router
	ch             driver.Conn
	a, b           string
	shop, foreign  projects.Project
	web, secret    projects.Placed
	webID, secID   string
	foreignMachine string
	owner          context.Context
	blocked        atomic.Bool
	days           atomic.Int32
}

func newScopeHTTP(t *testing.T) *scopeHTTP {
	t.Helper()
	ch, chConn := logtest.ClickHouse(t)
	pf := producttest.New(t)
	s := &scopeHTTP{pf: pf, a: pf.Instance, b: pf.Sibling, ch: chConn}
	s.days.Store(7)
	db := pf.Store.DB
	machine := func(id, tenant string) {
		_, err := db.Exec(`INSERT INTO sandbox_instances(id,session_id,tenant_id,instance_id,backend,image,lifecycle_state,workspace_incarnation)
 VALUES($1,$1,$2,$3,'firecracker','image','running','inc-1')`, id, "backend-"+tenant[:8], tenant)
		require.NoError(t, err)
	}
	place := func(tenant string, p projects.Project, slug, sandboxID string) projects.Placed {
		var rev int64
		require.NoError(t, db.Get(&rev, `SELECT revision FROM hosting_projects WHERE id=$1`, p.ID))
		placed, err := pf.Store.Place(t.Context(), tenant, p.ID, p.ProductionID,
			projects.Placement{Revision: rev, Slug: slug, Name: slug, SandboxID: sandboxID})
		require.NoError(t, err)
		return placed
	}
	var err error
	s.shop, err = pf.Store.Create(t.Context(), s.a, pf.Platform.UserID.String(), "shop", "Shop")
	require.NoError(t, err)
	s.foreign, err = pf.Store.Create(t.Context(), s.b, pf.Platform.UserID.String(), "shop", "Shop")
	require.NoError(t, err)
	s.webID, s.secID, s.foreignMachine = "web-"+s.a[:8], "secret-"+s.a[:8], "web-"+s.b[:8]
	machine(s.webID, s.a)
	machine(s.secID, s.a)
	machine(s.foreignMachine, s.b)
	s.web = place(s.a, s.shop, "web", s.webID)
	s.secret = place(s.a, s.shop, "secret", s.secID)
	place(s.b, s.foreign, "web", s.foreignMachine)
	_, err = db.Exec(`INSERT INTO sandbox_app_private_machines(sandbox_id,incarnation,tenant_id) VALUES($1,'inc-1',$2)`, s.secID, s.a)
	require.NoError(t, err)
	// Every interval began an hour ago, on the database's clock.
	_, err = db.Exec(`UPDATE hosting_placement_intervals SET valid_from=valid_from-interval '1 hour'`)
	require.NoError(t, err)

	instances := projects.Instances{s.a: {}, s.b: {}}
	s.server = &Server{}
	// The same predicate as cmd/serve's canManageAppVariables (appservices.Use):
	// a verified dashboard decision holding sandboxes.write.
	s.server.sandboxApps = &apps.Service{DB: db, Projects: pf.Store, AllowVariables: func(ctx context.Context, id string) bool {
		return projects.Access(ctx, id).Write
	}}
	s.server.SetSandboxLogHistory(ch, func(context.Context, string) (int, bool) { return int(s.days.Load()), true })
	s.server.SetHostingScopes(scopes.New(db, instances, pf.Store))
	retention.SetResolver(func(context.Context) (bool, error) { return s.blocked.Load(), nil })
	t.Cleanup(func() { retention.SetResolver(nil) })

	table := &HostingRoutes{}
	registerHostingScopeReads(table)
	s.router = mux.NewRouter()
	rows := table.Freeze()
	require.Len(t, rows, 8)
	for _, route := range rows {
		require.Equal(t, http.MethodPost, route.Method)
		require.Equal(t, "scopes", route.Owner)
		require.Equal(t, "scopes", route.Instances)
		require.Equal(t, AuthTenantVerified, route.Auth)
		s.router.Handle(route.Template, s.server.RequireVerifiedTenant(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			route.Handle(s.server, w, r)
		}))).Methods(route.Method)
	}
	s.owner = s.login(pf.Owner)
	return s
}

// login marks the dashboard session as the cloud console's, so the session
// re-check reads the platform database.
func (s *scopeHTTP) login(ctx context.Context) context.Context {
	return retention.WithPolicy(contextkeys.WithCloudUserID(ctx, s.pf.Platform.UserID.String()), false)
}

// viewer keeps only read permissions: no write, so no private right.
func (s *scopeHTTP) viewer(t *testing.T) context.Context {
	d, ok := entryaccess.RequestDecision(s.owner)
	require.True(t, ok)
	var drop []string
	for perm := range d.Perms {
		if !strings.HasSuffix(perm, ".read") && !strings.HasSuffix(perm, ".view") {
			drop = append(drop, perm)
		}
	}
	return producttest.Restrict(t, s.owner, "viewer", drop...)
}

func (s *scopeHTTP) lines(t *testing.T, lines ...logtest.Line) {
	t.Helper()
	logtest.Insert(t, s.ch, lines...)
}

func (s *scopeHTTP) post(t *testing.T, ctx context.Context, path, body string, want int, headers ...string) string {
	t.Helper()
	if path == scopeLogsStreamPath {
		// A stream let through by mistake ends instead of hanging the test.
		run, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		ctx = valueCtx{run, ctx}
	}
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	s.router.ServeHTTP(w, r)
	require.Equal(t, want, w.Code, "%s %s: %.400s", path, body, w.Body.String())
	if want != http.StatusUnauthorized { // the verified-tenant wrapper answers 401 itself
		require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
	}
	return w.Body.String()
}

func (s *scopeHTTP) seedLines(t *testing.T) {
	now := time.Now().UTC()
	at := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	s.lines(t,
		logtest.Line{Tenant: s.a, Sandbox: s.webID, Source: "app", TS: at(10), Text: "web app line"},
		logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: at(9), Text: "web exec line"},
		logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: at(8), Text: "web error line", Level: "error"},
		logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: at(7), Text: "web shell line", Source: "shell"},
		logtest.Line{Tenant: "intruder", Sandbox: s.webID, TS: at(6), Text: "intruder line"},
		logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: at(120), Text: "before placement line"},
		logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.secID, TS: at(5), Text: "secret env line"},
		logtest.Line{Tenant: s.b, Sandbox: s.foreignMachine, TS: at(4), Text: "foreign line"},
		logtest.Line{Tenant: "backend-" + s.b[:8], Sandbox: s.foreignMachine, TS: at(3), Text: "foreign exec line"},
	)
}

func (s *scopeHTTP) resource(p projects.Placed) string {
	return `"env":"production","kind":"` + p.Kind + `","id":"` + p.ComponentID + `"`
}

type scopePageJSON struct {
	Scope  scopes.Echo `json:"scope"`
	Rows   []scopeLine `json:"rows"`
	Before string      `json:"before"`
	Resume string      `json:"resume"`
	About  bool        `json:"about"`
}

func texts(t *testing.T, body string) []string {
	t.Helper()
	var page scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(body), &page))
	out := []string{}
	for _, r := range page.Rows {
		out = append(out, r.Line)
	}
	return out
}

func TestHostingScopeLogsHTTP(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	list := func(ctx context.Context, body string) []string {
		return texts(t, s.post(t, ctx, scopeLogsListPath, body, http.StatusOK))
	}

	// The owner reads both machines over the tenant pair; never the shell,
	// another tenant's stamp on the same machine, lines from before the
	// placement, or the other instance's machine.
	owner := list(s.owner, `{"project":"shop"}`)
	require.Equal(t, []string{"secret env line", "web error line", "web exec line", "web app line"}, owner)
	body := s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)
	for _, secret := range []string{"secret command", "intruder", "shell", "foreign", s.b, "backend-"} {
		require.NotContains(t, body, secret)
	}
	var page scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(body), &page))
	require.Equal(t, scopes.Echo{Level: "project", ProjectID: s.shop.ID}, page.Scope)
	require.NotEmpty(t, page.Resume)
	for _, r := range page.Rows {
		require.Equal(t, "sandbox", r.Kind)
	}

	// B1: a viewer has no private right, so the private machine is hidden at
	// every level, including its own resource.
	viewer := s.viewer(t)
	require.Equal(t, []string{"web error line", "web exec line", "web app line"}, list(viewer, `{"project":"shop"}`))
	require.Empty(t, list(viewer, `{"project":"shop",`+s.resource(s.secret)+`}`))
	require.Equal(t, []string{"secret env line"}, list(s.owner, `{"project":"shop",`+s.resource(s.secret)+`}`))
	require.Equal(t, []string{"web error line"}, list(viewer, `{"project":"shop","errors_only":true}`))
	require.Equal(t, []string{"web exec line"}, list(viewer, `{"project":"shop","search":"EXEC"}`))

	// The interval flag outlives the marker: removing the marker (as a
	// deleted private copy's cascade does) does not reveal the old output.
	_, err := s.pf.Store.DB.Exec(`DELETE FROM sandbox_app_private_machines WHERE sandbox_id=$1`, s.secID)
	require.NoError(t, err)
	require.Equal(t, []string{"web error line", "web exec line", "web app line"}, list(viewer, `{"project":"shop"}`))

	// Instance Logs is the caller's whole visible set, the same filters.
	require.Equal(t, owner, texts(t, s.post(t, s.owner, scopeInstanceListPath, `{}`, http.StatusOK)))
	require.Equal(t, []string{"web error line", "web exec line", "web app line"},
		texts(t, s.post(t, viewer, scopeInstanceListPath, `{}`, http.StatusOK)))

	// The other instance reads only its own.
	other := s.login(s.pf.Login(t, s.b))
	require.Equal(t, []string{"foreign exec line", "foreign line"}, list(other, `{"project":"shop"}`))
}

// One 404 for a missing, foreign, deleted or unreadable scope, and for any
// caller that is not a person on the dashboard.
func TestHostingScopeReadsNotFound(t *testing.T) {
	s := newScopeHTTP(t)
	missing := s.post(t, s.owner, scopeLogsListPath, `{"project":"nope"}`, http.StatusNotFound)
	require.Equal(t, `{"error":"resource not found"}`, strings.TrimSpace(missing))
	foreignComponent := `{"project":"shop","env":"production","kind":"sandbox","id":"` + s.foreignMachine + `"}`
	var foreignPlaced string
	require.NoError(t, s.pf.Store.DB.Get(&foreignPlaced, `SELECT component_id FROM hosting_placements WHERE sandbox_id=$1`, s.foreignMachine))
	for _, path := range []string{scopeLogsListPath, scopeLogsCountPath, scopeActivityPath, scopeMetricsPath, scopeUsagePath} {
		for _, body := range []string{
			`{"project":"nope"}`,
			`{"project":"` + s.foreign.ID + `"}`,
			`{"project":"shop","env":"staging"}`,
			foreignComponent,
			`{"project":"shop","env":"production","kind":"sandbox","id":"` + foreignPlaced + `"}`,
			`{"project":"shop","env":"production","kind":"postgres","id":"` + s.web.ComponentID + `"}`,
		} {
			require.Equal(t, missing, s.post(t, s.owner, path, body, http.StatusNotFound), path+" "+body)
		}
		// Agents, agent sandboxes, agent hops (context or header), API keys.
		for name, ctx := range map[string]context.Context{
			"hop":           contextkeys.WithAgentHop(s.owner, 1),
			"agent sandbox": sandbox.WithAgentSandbox(s.owner),
			"key":           contextkeys.WithAuthenticatedAPIKey(s.owner, s.a, "key"),
		} {
			require.Equal(t, missing, s.post(t, ctx, path, `{"project":"shop"}`, http.StatusNotFound), name)
		}
		require.Equal(t, missing, s.post(t, s.owner, path, `{"project":"shop"}`, http.StatusNotFound, contextkeys.AgentHopHeader, "2"))
	}
	for _, path := range []string{scopeInstanceListPath, scopeInstanceCountPath} {
		require.Equal(t, missing, s.post(t, contextkeys.WithAgentHop(s.owner, 1), path, `{}`, http.StatusNotFound))
	}
	// Not authenticated at all.
	s.post(t, t.Context(), scopeLogsListPath, `{"project":"shop"}`, http.StatusUnauthorized)
	// Outside the scopes set: the plain router 404 before any lookup.
	s.server.SetHostingScopes(scopes.New(s.pf.Store.DB, projects.Instances{s.b: {}}, s.pf.Store))
	got := s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusNotFound)
	require.Equal(t, "404 page not found\n", got)
}

func TestHostingScopeReadsBadRequests(t *testing.T) {
	s := newScopeHTTP(t)
	for _, tc := range []struct{ path, body string }{
		{scopeLogsListPath, `{}`},
		{scopeLogsListPath, `{"project":"shop","tenant":"x"}`},
		{scopeLogsListPath, `{"project":"shop"}{}`},
		{scopeLogsListPath, `{"project":"shop","from":"2026-12-01"}`},
		{scopeLogsListPath, `{"project":"shop","to":"2026-12-10T00:00:00+01:00"}`},
		{scopeLogsListPath, `{"project":"shop","resume":"x"}`},
		{scopeLogsListPath, `{"project":"shop","month":"2026-12"}`},
		{scopeLogsListPath, `{"project":"shop","before":"bad"}`},
		{scopeLogsListPath, `{"project":"shop","search":"` + strings.Repeat("a", 257) + `"}`},
		{scopeInstanceListPath, `{"project":"shop"}`},
		{scopeActivityPath, `{"project":"shop","search":"a"}`},
		{scopeMetricsPath, `{"project":"shop","range":"30d"}`},
		{scopeUsagePath, `{"project":"shop","month":"december"}`},
		{scopeLogsStreamPath, `{"project":"shop","to":"2026-12-10T00:00:00Z"}`},
	} {
		s.post(t, s.owner, tc.path, tc.body, http.StatusBadRequest)
	}
	s.post(t, s.owner, scopeLogsListPath+"?project=shop", `{"project":"shop"}`, http.StatusBadRequest)
	s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusBadRequest, "Content-Type", "text/plain")
	// A cookie write from another origin is refused before decoding.
	s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusForbidden, "Cookie", "local=x", "Origin", "https://other.invalid")
}

// R4: every route that returns machine output or metrics refuses under zero
// retention, before any lookup, whether the request's own policy or a fresh
// resolution says so; Activity answers an empty feed.
func TestHostingScopeReadsZeroRetention(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	refused := func(ctx context.Context) {
		for _, tc := range []struct{ path, body string }{
			{scopeLogsListPath, `{"project":"shop"}`},
			{scopeLogsListPath, `{"project":"nope"}`},
			{scopeLogsCountPath, `{"project":"shop"}`},
			{scopeLogsStreamPath, `{"project":"shop"}`},
			{scopeInstanceListPath, `{}`},
			{scopeInstanceCountPath, `{}`},
			{scopeMetricsPath, `{"project":"shop"}`},
		} {
			got := s.post(t, ctx, tc.path, tc.body, http.StatusForbidden)
			require.Contains(t, got, "retention")
			require.NotContains(t, got, "line")
		}
	}
	// The request says off, the instance's current policy says on.
	s.blocked.Store(true)
	refused(s.owner)
	// The request itself says on.
	s.blocked.Store(false)
	blocked := retention.WithPolicy(s.owner, true)
	refused(blocked)
	var page scopeActivityPage
	require.NoError(t, json.Unmarshal([]byte(s.post(t, blocked, scopeActivityPath, `{"project":"shop"}`, http.StatusOK)), &page))
	require.Empty(t, page.Rows)
	// And back on, everything reads again.
	s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)
}

// B2: the session and the membership are checked again on every read.
func TestHostingScopeReadsRecheck(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)
	// observability.read on both decisions for logs; sandboxes.read too.
	for _, perm := range []string{"observability.read", "sandboxes.read"} {
		ctx := producttest.Restrict(t, s.owner, "owner", perm)
		s.post(t, ctx, scopeLogsListPath, `{"project":"shop"}`, http.StatusNotFound)
		s.post(t, ctx, scopeInstanceListPath, `{}`, http.StatusNotFound)
		s.post(t, ctx, scopeInstanceCountPath, `{}`, http.StatusNotFound)
	}
	// Metrics needs only sandboxes.read.
	s.post(t, producttest.Restrict(t, s.owner, "owner", "observability.read"), scopeMetricsPath, `{"project":"shop"}`, http.StatusOK)
	// A membership that changed since the request was admitted.
	d, _ := entryaccess.RequestDecision(s.owner)
	d.MembershipID = "another-membership"
	s.post(t, entryaccess.WithDecision(s.owner, d), scopeLogsListPath, `{"project":"shop"}`, http.StatusNotFound)
	// A revoked session.
	s.pf.Platform.RevokeIdentitySession(t, s.pf.Upstream)
	for _, path := range []string{scopeLogsListPath, scopeLogsCountPath, scopeMetricsPath, scopeLogsStreamPath} {
		got := s.post(t, s.owner, path, `{"project":"shop"}`, http.StatusNotFound)
		require.NotContains(t, got, "line")
	}
	s.post(t, s.owner, scopeInstanceListPath, `{}`, http.StatusNotFound)
}

type countsJSON struct {
	Counts []struct {
		Level string  `json:"level"`
		Count *uint64 `json:"count"`
		About bool    `json:"about"`
	} `json:"counts"`
}

// R4: "x of y" totals come from one visible set; a part never exceeds its
// whole, and the resource total equals what its list returns.
func TestHostingScopeLogsCount(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	count := func(ctx context.Context, body string) map[string]uint64 {
		var c countsJSON
		require.NoError(t, json.Unmarshal([]byte(s.post(t, ctx, scopeLogsCountPath, body, http.StatusOK)), &c))
		out := map[string]uint64{}
		for _, row := range c.Counts {
			require.NotNil(t, row.Count, row.Level)
			require.False(t, row.About, row.Level)
			out[row.Level] = *row.Count
		}
		return out
	}
	web := `{"project":"shop",` + s.resource(s.web) + `}`
	require.Equal(t, map[string]uint64{"resource": 3, "environment": 4, "project": 4, "instance": 4}, count(s.owner, web))
	viewer := s.viewer(t)
	require.Equal(t, map[string]uint64{"resource": 3, "environment": 3, "project": 3, "instance": 3}, count(viewer, web))
	require.Equal(t, map[string]uint64{"resource": 0, "environment": 3, "project": 3, "instance": 3},
		count(viewer, `{"project":"shop",`+s.resource(s.secret)+`}`))
	require.Len(t, texts(t, s.post(t, viewer, scopeLogsListPath, web, http.StatusOK)), 3)
	var inst countsJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, viewer, scopeInstanceCountPath, `{}`, http.StatusOK)), &inst))
	require.Equal(t, uint64(3), *inst.Counts[0].Count)

	// An uncertain member makes every total of its trail "about".
	_, err := s.pf.Store.DB.Exec(`UPDATE hosting_placement_intervals SET uncertain=true WHERE sandbox_id=$1`, s.webID)
	require.NoError(t, err)
	var c countsJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsCountPath, web, http.StatusOK)), &c))
	for _, row := range c.Counts {
		require.True(t, row.About, row.Level)
	}
	var page scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath, web, http.StatusOK)), &page))
	require.True(t, page.About)
}

// Pages chain through an opaque token bound to the view; a token from a
// different view or filter is refused, never honored.
func TestHostingScopeLogsPaging(t *testing.T) {
	s := newScopeHTTP(t)
	now := time.Now().UTC()
	var batch []logtest.Line
	for i := 0; i < loghistory.ScopePageLimit+20; i++ {
		batch = append(batch, logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.webID, TS: now.Add(-time.Duration(i+1) * time.Second),
			Text: "paged", Block: "b", Seq: uint32(i)})
	}
	s.lines(t, batch...)
	var first, second scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)), &first))
	require.Len(t, first.Rows, loghistory.ScopePageLimit)
	require.NotEmpty(t, first.Before)
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath, `{"project":"shop","before":"`+first.Before+`"}`, http.StatusOK)), &second))
	require.Len(t, second.Rows, 20)
	require.Empty(t, second.Before)
	seen := map[string]bool{}
	for _, r := range append(first.Rows, second.Rows...) {
		require.False(t, seen[r.ID])
		seen[r.ID] = true
	}
	// Another filter, or another caller's view, cannot reuse the token.
	s.post(t, s.owner, scopeLogsListPath, `{"project":"shop","search":"x","before":"`+first.Before+`"}`, http.StatusConflict)
	s.post(t, s.viewer(t), scopeLogsListPath, `{"project":"shop","before":"`+first.Before+`"}`, http.StatusConflict)
	s.post(t, s.owner, scopeLogsListPath, `{"project":"shop",`+s.resource(s.web)+`,"before":"`+first.Before+`"}`, http.StatusConflict)
}

// valueCtx serves values from one context and cancellation from another.
type valueCtx struct {
	context.Context
	values context.Context
}

func (c valueCtx) Value(key any) any {
	if v := c.values.Value(key); v != nil {
		return v
	}
	return c.Context.Value(key)
}

// The live stream sends lines by ingestion. It ends with scope_changed as
// soon as the member set changes, and with access_lost when the caller may
// no longer read.
func TestHostingScopeLogsStream(t *testing.T) {
	s := newScopeHTTP(t)
	now := time.Now().UTC()
	s.lines(t, logtest.Line{Tenant: s.a, Sandbox: s.webID, Source: "app", TS: now.Add(-time.Second), Text: "live web line"},
		logtest.Line{Tenant: "backend-" + s.a[:8], Sandbox: s.secID, TS: now.Add(-time.Second), Text: "live secret line"},
		logtest.Line{Tenant: s.b, Sandbox: s.foreignMachine, TS: now.Add(-time.Second), Text: "live foreign line"})
	stream := func(ctx context.Context, body string, change func()) string {
		run, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(valueCtx{run, ctx}, http.MethodPost, scopeLogsStreamPath, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		done := make(chan struct{})
		go func() { defer close(done); s.router.ServeHTTP(w, r) }()
		time.Sleep(time.Second)
		change()
		<-done
		require.NoError(t, run.Err(), "the stream ended by itself")
		require.Equal(t, "text/event-stream", w.Header().Get("Content-Type"))
		return w.Body.String()
	}
	viewer := s.viewer(t)
	got := stream(viewer, `{"project":"shop"}`, func() {
		_, err := s.pf.Store.DB.Exec(`DELETE FROM hosting_placements WHERE sandbox_id=$1`, s.secID)
		require.NoError(t, err)
	})
	require.Contains(t, got, "event: line\n")
	require.Contains(t, got, "live web line")
	require.Contains(t, got, "event: checkpoint\n")
	require.NotContains(t, got, "live secret line")
	require.NotContains(t, got, "live foreign line")
	require.True(t, strings.HasSuffix(got, "event: end\ndata: {\"reason\":\"scope_changed\"}\n\n"), got)

	// A resume token from the list continues the stream; a token for another
	// filter is refused before the stream starts.
	var page scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)), &page))
	s.post(t, s.owner, scopeLogsStreamPath, `{"project":"shop","search":"x","resume":"`+page.Resume+`"}`, http.StatusConflict)
	got = stream(s.owner, `{"project":"shop","resume":"`+page.Resume+`"}`, func() {
		s.blocked.Store(true)
	})
	require.True(t, strings.HasSuffix(got, "event: end\ndata: {\"reason\":\"access_lost\"}\n\n"), got)
}

// Metrics: series of member resources, machine numbers only for visible
// machines and only over the window's own tenants.
func TestHostingScopeMetrics(t *testing.T) {
	s := newScopeHTTP(t)
	db := s.pf.Store.DB
	_, err := db.Exec(`INSERT INTO sandbox_metrics_history(sandbox_id,tenant_id,cpu_percent,collected_at) VALUES
 ($1,$3,11,now()-interval '5 minutes'),($2,$3,22,now()-interval '5 minutes'),($1,'intruder',99,now()-interval '1 minute')`,
		s.webID, s.secID, "backend-"+s.a[:8])
	require.NoError(t, err)
	read := func(ctx context.Context) map[string]float64 {
		var page scopeMetricsPage
		require.NoError(t, json.Unmarshal([]byte(s.post(t, ctx, scopeMetricsPath, `{"project":"shop"}`, http.StatusOK)), &page))
		out := map[string]float64{}
		for _, m := range page.Machines {
			out[m.SandboxID] = m.CPUPercent
		}
		require.Equal(t, "24h", page.Range)
		return out
	}
	require.Equal(t, map[string]float64{s.webID: 11, s.secID: 22}, read(s.owner))
	require.Equal(t, map[string]float64{s.webID: 11}, read(s.viewer(t)))
	require.Contains(t, s.post(t, s.owner, scopeMetricsPath, `{"project":"shop"}`, http.StatusOK), `"truncated":false`)
}

// Activity follows the overview's rules within the scope and pages by an
// opaque cursor.
func TestHostingScopeActivity(t *testing.T) {
	s := newScopeHTTP(t)
	db := s.pf.Store.DB
	_, err := db.Exec(`DELETE FROM hosting_activity`)
	require.NoError(t, err)
	// Rows before a placement are not its activity; place everything an hour ago.
	_, err = db.Exec(`UPDATE hosting_placements SET placed_at=placed_at-interval '1 hour'`)
	require.NoError(t, err)
	activity := func(tenant string, p projects.Project, sandboxID string, ago int) {
		_, err := db.Exec(`INSERT INTO hosting_activity(tenant_id,project_id,environment_id,placement_id,occurred_at,actor_id,action,
 component_id,component_name,resource_kind,sandbox_id,incarnation)
 SELECT tenant_id,project_id,environment_id,placement_id,now()-$3*interval '1 millisecond','user','release_served',component_id,'web','sandbox',sandbox_id,incarnation
 FROM hosting_placements WHERE tenant_id=$1 AND sandbox_id=$2`, tenant, sandboxID, ago)
		require.NoError(t, err)
	}
	for i := 0; i < 55; i++ {
		activity(s.a, s.shop, s.webID, i)
	}
	activity(s.b, s.foreign, s.foreignMachine, 1)
	var first, second scopeActivityPage
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeActivityPath, `{"project":"shop",`+s.resource(s.web)+`}`, http.StatusOK)), &first))
	require.Len(t, first.Rows, projects.ScopeActivityLimit)
	require.NotEmpty(t, first.Before)
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeActivityPath,
		`{"project":"shop",`+s.resource(s.web)+`,"before":"`+first.Before+`"}`, http.StatusOK)), &second))
	require.Len(t, second.Rows, 5)
	var project scopeActivityPage
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeActivityPath, `{"project":"shop"}`, http.StatusOK)), &project))
	require.NotEmpty(t, project.Rows)
	raw, err := json.Marshal(project.Rows)
	require.NoError(t, err)
	require.NotContains(t, string(raw), s.foreignMachine)
	var foreign scopeActivityPage
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.login(s.pf.Login(t, s.b)), scopeActivityPath, `{"project":"shop"}`, http.StatusOK)), &foreign))
	raw, err = json.Marshal(foreign.Rows)
	require.NoError(t, err)
	require.NotContains(t, string(raw), s.webID)
	require.NotEmpty(t, foreign.Rows)
	var none scopeActivityPage
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeActivityPath, `{"project":"shop",`+s.resource(s.secret)+`}`, http.StatusOK)), &none))
	require.Empty(t, none.Rows)
}

// R3: Usage books each ledger row to its own project and environment, and is
// unavailable, not empty, while the ledger is off.
func TestHostingScopeUsage(t *testing.T) {
	s := newScopeHTTP(t)
	var off scopeUsagePage
	require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeUsagePath, `{"project":"shop"}`, http.StatusOK)), &off))
	require.False(t, off.Available)

	db := s.pf.Store.DB
	prices := pricing.NewCache(db)
	require.NoError(t, prices.Reload(t.Context()))
	s.server.HostingPrices = prices
	s.server.SetHostingUsage(usage.New(db, projects.Instances{s.a: {}, s.b: {}}, prices, s.server.sandboxApps), nil)
	other, err := s.pf.Store.Create(t.Context(), s.a, s.pf.Platform.UserID.String(), "other", "Other")
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO hosting_usage_periods(tenant_id,month,started_at,through)
 SELECT $1,m::date,m AT TIME ZONE 'UTC',greatest(now(),(m AT TIME ZONE 'UTC')+interval '60 seconds')
 FROM (SELECT date_trunc('month',now() AT TIME ZONE 'UTC') AS m) x`, s.a)
	require.NoError(t, err)
	// One row booked to shop, one row of the same machine booked to other
	// (it was there when the row was posted).
	for _, p := range []struct{ project, env, quantity string }{{s.shop.ID, s.shop.ProductionID, "60"}, {other.ID, other.ProductionID, "7"}} {
		_, err = db.Exec(`INSERT INTO hosting_usage_entries(tenant_id,posted_month,usage_month,source_key,binding_id,metric,dimension,
 project_id,environment_id,component_id,placement_id,kind,origin_id,origin_incarnation,sandbox_id,incarnation,
 quantity,quality,slice_start,slice_end)
 SELECT $1,p.month,p.month,'source-'||$2,gen_random_uuid(),'compute','small',$2,$3,$4,gen_random_uuid(),'sandbox',$5,'inc-1',$5,'inc-1',
 $6::numeric,'measured',p.started_at,p.started_at+interval '60 seconds'
 FROM hosting_usage_periods p WHERE p.tenant_id=$1`, s.a, p.project, p.env, s.web.ComponentID, s.webID, p.quantity)
		require.NoError(t, err)
	}
	read := func(project string) []usage.Detail {
		var page struct {
			Available bool          `json:"available"`
			Usage     usage.Project `json:"usage"`
		}
		require.NoError(t, json.Unmarshal([]byte(s.post(t, s.owner, scopeUsagePath, `{"project":"`+project+`"}`, http.StatusOK)), &page))
		require.True(t, page.Available)
		require.Equal(t, project == "shop", page.Usage.ProjectID == s.shop.ID)
		return page.Usage.Rows
	}
	quantities := func(rows []usage.Detail) []string {
		var out []string
		for _, r := range rows {
			if r.Metric == "compute" && r.Quantity != nil {
				out = append(out, *r.Quantity)
			}
		}
		return out
	}
	require.Equal(t, []string{"60"}, quantities(read("shop")))
	require.Equal(t, []string{"7"}, quantities(read("other")))
	// Whether the caller sees every row is said from their rights alone: the
	// answer is the same with and without a private machine in the project.
	full := func(ctx context.Context) bool {
		var page struct {
			FullView bool `json:"full_view"`
		}
		got := s.post(t, ctx, scopeUsagePath, `{"project":"shop"}`, http.StatusOK)
		require.NotContains(t, got, s.secID)
		require.NoError(t, json.Unmarshal([]byte(got), &page))
		return page.FullView
	}
	viewer := s.viewer(t)
	require.True(t, full(s.owner))
	require.False(t, full(viewer))
	_, err = db.Exec(`DELETE FROM sandbox_app_private_machines WHERE sandbox_id=$1`, s.secID)
	require.NoError(t, err)
	require.True(t, full(s.owner))
	require.False(t, full(viewer))
	// Another environment has no ledger rows: an empty answer, not the 404.
	_, err = db.Exec(`INSERT INTO hosting_environments(id,tenant_id,project_id,slug,name,kind) VALUES('qa-'||$2,$1,$2,'qa','QA','standing')`,
		s.a, s.shop.ID)
	require.NoError(t, err)
	require.JSONEq(t, `{"scope":{"level":"environment","project_id":"`+s.shop.ID+`","environment_id":"qa-`+s.shop.ID+`"},"available":true,"full_view":true,"usage":null}`,
		s.post(t, s.owner, scopeUsagePath, `{"project":"shop","env":"qa"}`, http.StatusOK))
	// A product resource has no ledger rows: available, nothing to show.
	s.post(t, s.owner, scopeUsagePath, `{"project":"`+s.foreign.ID+`"}`, http.StatusNotFound)
}

// The fresh decision comes from the platform database, not the request: a
// role change, a removed membership and a revoked device credential all take
// effect on the next read. Owner decision 2 (recommended default): a member
// reads Production Logs. The private right is the plan's (5.2), Write and
// AllowVariables on both decisions, which a built-in member holds, exactly as
// master's CanAccessMachine; a viewer does not.
func TestHostingScopeReadsLiveRole(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	role := func(r string) {
		s.pf.Platform.Exec(t, `UPDATE everstack.organization_members SET role=$1 WHERE user_id=$2 AND organization_id=$3`,
			r, s.pf.Platform.UserID, s.pf.Org)
	}
	all := []string{"secret env line", "web error line", "web exec line", "web app line"}
	public := []string{"web error line", "web exec line", "web app line"}
	read := func(ctx context.Context) ([]string, map[string]float64) {
		lines := texts(t, s.post(t, ctx, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK))
		inst := texts(t, s.post(t, ctx, scopeInstanceListPath, `{}`, http.StatusOK))
		require.Equal(t, lines, inst)
		var c countsJSON
		require.NoError(t, json.Unmarshal([]byte(s.post(t, ctx, scopeLogsCountPath, `{"project":"shop"}`, http.StatusOK)), &c))
		require.Equal(t, uint64(len(lines)), *c.Counts[0].Count)
		var m scopeMetricsPage
		require.NoError(t, json.Unmarshal([]byte(s.post(t, ctx, scopeMetricsPath, `{"project":"shop"}`, http.StatusOK)), &m))
		machines := map[string]float64{}
		for _, n := range m.Machines {
			machines[n.SandboxID] = n.CPUPercent
		}
		return lines, machines
	}
	_, err := s.pf.Store.DB.Exec(`INSERT INTO sandbox_metrics_history(sandbox_id,tenant_id,cpu_percent,collected_at) VALUES
 ($1,$3,11,now()-interval '5 minutes'),($2,$3,22,now()-interval '5 minutes')`, s.webID, s.secID, "backend-"+s.a[:8])
	require.NoError(t, err)

	role("member")
	member := s.login(s.pf.Login(t, s.a))
	d, _ := entryaccess.RequestDecision(member)
	require.Equal(t, "member", d.Role)
	lines, machines := read(member)
	require.Equal(t, all, lines)
	require.Len(t, machines, 2)

	role("viewer")
	viewer := s.login(s.pf.Login(t, s.a))
	lines, machines = read(viewer)
	require.Equal(t, public, lines)
	require.Equal(t, map[string]float64{s.webID: 11}, machines)

	// An owner demoted after the request was admitted reads as the viewer.
	role("owner")
	owner := s.login(s.pf.Login(t, s.a))
	var page scopePageJSON
	require.NoError(t, json.Unmarshal([]byte(s.post(t, owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)), &page))
	require.Equal(t, all, texts(t, s.post(t, owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)))
	role("viewer")
	require.Equal(t, public, texts(t, s.post(t, owner, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)))
	// The owner's resume token no longer fits the demoted view.
	s.post(t, owner, scopeLogsStreamPath, `{"project":"shop","resume":"`+page.Resume+`"}`, http.StatusConflict)

	// A removed membership reads nothing.
	s.pf.Platform.Exec(t, `DELETE FROM everstack.organization_members WHERE user_id=$1`, s.pf.Platform.UserID)
	for _, path := range []string{scopeLogsListPath, scopeLogsCountPath, scopeMetricsPath, scopeLogsStreamPath} {
		s.post(t, owner, path, `{"project":"shop"}`, http.StatusNotFound)
	}
	s.post(t, owner, scopeInstanceListPath, `{}`, http.StatusNotFound)
}

// A device (CLI) login is re-checked against the credential revocation list
// and its own expiry instead of the cookie session.
func TestHostingScopeReadsDeviceLogin(t *testing.T) {
	s := newScopeHTTP(t)
	s.seedLines(t)
	user := s.pf.Platform.UserID.String()
	login := func(expires time.Time) context.Context {
		return deviceauth.WithVerifiedLogin(s.owner, deviceauth.Login{UserID: user, InstanceID: s.a, OrganizationID: s.pf.Org,
			IssuedAt: time.Now().Add(-time.Hour), ExpiresAt: expires})
	}
	cli := login(time.Now().Add(time.Hour))
	require.Len(t, texts(t, s.post(t, cli, scopeLogsListPath, `{"project":"shop"}`, http.StatusOK)), 4)
	s.post(t, login(time.Now().Add(-time.Minute)), scopeLogsListPath, `{"project":"shop"}`, http.StatusNotFound)
	other := deviceauth.WithVerifiedLogin(s.owner, deviceauth.Login{UserID: "20000000-0000-4000-8000-000000000009", InstanceID: s.a,
		OrganizationID: s.pf.Org, IssuedAt: time.Now().Add(-time.Hour), ExpiresAt: time.Now().Add(time.Hour)})
	s.post(t, other, scopeLogsListPath, `{"project":"shop"}`, http.StatusNotFound)
	s.pf.Platform.Exec(t, `INSERT INTO everstack.user_credential_revocations(user_id,revoked_at) VALUES($1,now())`, user)
	for _, path := range []string{scopeLogsListPath, scopeLogsCountPath, scopeMetricsPath, scopeLogsStreamPath} {
		s.post(t, cli, path, `{"project":"shop"}`, http.StatusNotFound)
	}
}
