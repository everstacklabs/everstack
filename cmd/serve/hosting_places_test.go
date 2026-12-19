package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

const placesRoot = hostingRoot + "/scopes/places"

func placesRoutes(kind, id string) []struct{ method, path string } {
	return []struct{ method, path string }{
		{http.MethodGet, placesRoot},
		{http.MethodPut, placesRoot + "/pins/" + kind + "/" + id},
		{http.MethodDelete, placesRoot + "/pins/" + kind + "/" + id},
		{http.MethodPost, placesRoot + "/recents/" + kind + "/" + id},
		{http.MethodPut, placesRoot + "/recents/" + kind + "/" + id},
	}
}

func TestHostingPersonalFromEnv(t *testing.T) {
	nav := projects.Instances{"one": {}, "two": {}}
	for _, tc := range []struct {
		name, enabled, ids string
		nav                projects.Instances
		want               []string
		err                bool
	}{
		{name: "unset", ids: "one", nav: nav},
		{name: "off", enabled: "false", ids: "one", nav: nav},
		{name: "nav off", enabled: "true", ids: "one"},
		{name: "listed", enabled: "true", ids: "one", nav: nav, want: []string{"one"}},
		{name: "outside nav ignored", enabled: "true", ids: "one,three", nav: nav, want: []string{"one"}},
		{name: "only outside", enabled: "true", ids: "three", nav: nav},
		{name: "empty", enabled: "true", nav: nav, err: true},
		{name: "wildcard", enabled: "true", ids: "*", nav: nav, err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_PERSONAL_ENABLED", tc.enabled)
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_PERSONAL_INSTANCES", tc.ids)
			got, err := hostingNavSubset(tc.nav, "EVS_HOSTING_DEPLOYMENTS_PERSONAL", errHostingPersonalInstances)
			if tc.err {
				require.ErrorIs(t, err, errHostingPersonalInstances)
				return
			}
			require.NoError(t, err)
			if tc.want == nil {
				require.Empty(t, got)
				return
			}
			require.Equal(t, tc.want, got.IDs())
		})
	}
	// It reaches the gateway through the nav parse, narrowed to the nav set.
	t.Setenv("EVS_HOSTING_DEPLOYMENTS_NAV_ENABLED", "true")
	t.Setenv("EVS_HOSTING_DEPLOYMENTS_NAV_INSTANCES", "one")
	t.Setenv("EVS_HOSTING_DEPLOYMENTS_PERSONAL_ENABLED", "true")
	t.Setenv("EVS_HOSTING_DEPLOYMENTS_PERSONAL_INSTANCES", "one,two")
	got, err := hostingDeploymentsFromEnv(nav)
	require.NoError(t, err)
	require.Equal(t, []string{"one"}, got.personal.IDs())
}

// With the personal switch off, and for every instance outside its list,
// the routes answer exactly as a path that was never registered, and the
// capability response has no deployments_personal key: the console keeps
// browser storage.
func TestHostingPlacesGateOffMatchesMaster(t *testing.T) {
	both := projects.Instances{"one": {}, "two": {}}
	off := deploymentsFixture(t, both, hostingDeployments{instances: both})
	on := deploymentsFixture(t, both, hostingDeployments{instances: both, personal: projects.Instances{"one": {}}})
	for _, h := range []*hostingHTTP{off, on} {
		h.create(t, "one")
		h.create(t, "two")
	}
	for _, caller := range []int{0, 3, 4} {
		for _, tenant := range []string{"one", "two", "unlisted"} {
			ctx := deploymentsLogin(t, caller, tenant, "person")
			master := answer(off, ctx, http.MethodGet, hostingRoot+"/scopes/never-registered")
			require.Equal(t, http.StatusNotFound, master.Code)
			for _, route := range placesRoutes("project", "p") {
				require.Equal(t, master, answer(off, ctx, route.method, route.path), route.path)
				if tenant != "one" {
					require.Equal(t, master, answer(on, ctx, route.method, route.path), "%s %s caller=%d tenant=%s", route.method, route.path, caller, tenant)
				}
			}
			if caller != 4 && tenant != "unlisted" {
				require.NotContains(t, off.call(t, ctx, http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK), "deployments_personal")
			}
		}
	}
	var flags map[string]bool
	require.NoError(t, json.Unmarshal([]byte(on.call(t, deploymentsLogin(t, 0, "one", "person"), http.MethodGet,
		hostingRoot+"/capabilities", "", http.StatusOK)), &flags))
	require.True(t, flags["deployments_personal"])
	require.True(t, flags["deployments_nav"])
	require.NotContains(t, on.call(t, deploymentsLogin(t, 0, "two", "person"), http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK),
		"deployments_personal")
	require.NoError(t, json.Unmarshal([]byte(on.call(t, contextkeys.WithAgentHop(deploymentsLogin(t, 0, "one", "person"), 1),
		http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)), &flags))
	require.False(t, flags["deployments_personal"], "an agent never gets it")
	departed := withDecision(t, deploymentsLogin(t, 0, "one", "person"), func(d *entryaccess.Decision) { d.Role = "" })
	require.NoError(t, json.Unmarshal([]byte(on.call(t, departed, http.MethodGet,
		hostingRoot+"/capabilities", "", http.StatusOK)), &flags))
	require.False(t, flags["deployments_personal"], "a person without a role in the organization never gets it")
}

func withDecision(t *testing.T, ctx context.Context, change func(*entryaccess.Decision)) context.Context {
	t.Helper()
	d, ok := entryaccess.RequestDecision(ctx)
	require.True(t, ok)
	change(&d)
	return entryaccess.WithDecision(ctx, d)
}

func TestHostingPlacesRoutes(t *testing.T) {
	both := projects.Instances{"one": {}, "two": {}}
	h := deploymentsFixture(t, both, hostingDeployments{instances: both, personal: both})
	p := h.create(t, "one")
	h.place(t, "one", p)
	foreign := h.create(t, "two")
	h.place(t, "two", foreign)
	owner := deploymentsLogin(t, 0, "one", "person")
	call := func(ctx context.Context, method, path string, want int) (string, http.Header) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, method, path, nil))
		require.Equal(t, want, w.Code, "%s %s: %s", method, path, w.Body.String())
		return w.Body.String(), w.Header()
	}
	list := func(ctx context.Context) string {
		t.Helper()
		body, header := call(ctx, http.MethodGet, placesRoot, http.StatusOK)
		require.Equal(t, "no-store", header.Get("Cache-Control"))
		return body
	}
	require.JSONEq(t, `{"pins":[],"recents":[]}`, list(owner))

	_, header := call(owner, http.MethodPut, placesRoot+"/pins/project/"+p.ID, http.StatusNoContent)
	require.Equal(t, "no-store", header.Get("Cache-Control"))
	call(owner, http.MethodPost, placesRoot+"/recents/project/"+p.ID, http.StatusNoContent)
	body := list(owner)
	var got struct {
		Pins []struct {
			Kind, ID, Name string
			Project        struct{ Slug string } `json:"project"`
		} `json:"pins"`
		Recents []struct{ Kind, ID string } `json:"recents"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &got))
	require.Len(t, got.Pins, 1)
	require.Equal(t, p.ID, got.Pins[0].ID)
	require.Equal(t, "Shop", got.Pins[0].Name)
	require.Equal(t, "shop-one", got.Pins[0].Project.Slug)
	require.Len(t, got.Recents, 1)

	// The same person id in another instance sees and writes none of it,
	// and cannot name the first instance's project.
	other := deploymentsLogin(t, 0, "two", "person")
	require.JSONEq(t, `{"pins":[],"recents":[]}`, list(other))
	call(other, http.MethodPut, placesRoot+"/pins/project/"+p.ID, http.StatusNotFound)
	call(other, http.MethodPost, placesRoot+"/recents/project/"+p.ID, http.StatusNotFound)
	call(other, http.MethodPut, placesRoot+"/recents/project/"+p.ID, http.StatusNotFound)
	call(other, http.MethodDelete, placesRoot+"/pins/project/"+p.ID, http.StatusNoContent)
	call(owner, http.MethodPut, placesRoot+"/pins/project/"+foreign.ID, http.StatusNotFound)
	require.Contains(t, list(owner), p.ID, "unpinning in another instance leaves mine")
	// Another person in the same instance starts empty.
	require.JSONEq(t, `{"pins":[],"recents":[]}`, list(deploymentsLogin(t, 0, "one", "someone-else")))

	// A missing thing and an unknown kind are one 404 with one body.
	missing, _ := call(owner, http.MethodPut, placesRoot+"/pins/project/nope", http.StatusNotFound)
	unknown, _ := call(owner, http.MethodPut, placesRoot+"/pins/agent/"+p.ID, http.StatusNotFound)
	foreignBody, _ := call(owner, http.MethodPut, placesRoot+"/pins/project/"+foreign.ID, http.StatusNotFound)
	require.Equal(t, missing, unknown)
	require.Equal(t, missing, foreignBody)

	// A person who left the organization, once the entry decision follows
	// (at most 30 seconds, as on the entry page): it refuses them or carries
	// no role. Their rows stay, but nothing is served or written.
	for name, ctx := range map[string]context.Context{
		"refused": withDecision(t, owner, func(d *entryaccess.Decision) { d.Allowed, d.Perms = false, nil }),
		"no role": withDecision(t, owner, func(d *entryaccess.Decision) { d.Role = "" }),
	} {
		for _, route := range placesRoutes("project", p.ID) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, route.method, route.path, nil))
			require.Contains(t, []int{http.StatusForbidden, http.StatusNotFound}, w.Code, "%s %s %s", name, route.method, route.path)
			require.NotContains(t, w.Body.String(), "Shop", name)
			require.NotContains(t, w.Body.String(), p.ID, name)
		}
	}
	var pins int
	require.NoError(t, h.store.DB.Get(&pins, `SELECT count(*) FROM hosting_user_pins WHERE tenant_id='one' AND platform_user_id='person'`))
	require.Equal(t, 1, pins, "a refused caller changed nothing")

	// An API key, an agent hop, an agent sandbox and a session without a
	// platform user are refused before any lookup.
	for name, ctx := range map[string]context.Context{
		"key":           hostingCallers[4].context(t.Context(), "one"),
		"agent hop":     contextkeys.WithAgentHop(owner, 1),
		"agent sandbox": sandbox.WithAgentSandbox(owner),
		"no person":     hostingCallers[0].context(t.Context(), "one"),
	} {
		for _, route := range placesRoutes("project", p.ID) {
			got, _ := call(ctx, route.method, route.path, http.StatusForbidden)
			require.NotContains(t, got, "Shop", name)
		}
	}
	// No request input but the path: not a body, not a query.
	for _, route := range placesRoutes("project", p.ID) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(owner, route.method, route.path, strings.NewReader(`{"person":"x"}`)))
		require.Equal(t, http.StatusBadRequest, w.Code, route.path)
		call(owner, route.method, route.path+"?person=x", http.StatusBadRequest)
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, placesRoot},
		{http.MethodGet, placesRoot + "/pins/project/" + p.ID},
		{http.MethodDelete, placesRoot + "/recents/project/" + p.ID},
	} {
		call(owner, tc.method, tc.path, http.StatusMethodNotAllowed)
	}

	// Unpin, then the list is empty of pins.
	call(owner, http.MethodDelete, placesRoot+"/pins/project/"+p.ID, http.StatusNoContent)
	require.NoError(t, json.Unmarshal([]byte(list(owner)), &got))
	require.Empty(t, got.Pins)
}

// Every write is a cookie-authenticated request with the console's
// cross-site guard. A refused request writes nothing.
func TestHostingPlacesRefuseCrossSite(t *testing.T) {
	one := projects.Instances{"one": {}}
	h := deploymentsFixture(t, one, hostingDeployments{instances: one, personal: one})
	p := h.create(t, "one")
	owner := deploymentsLogin(t, 0, "one", "person")
	send := func(method, path string, header map[string]string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(owner, method, path, http.NoBody)
		r.Header.Set("Cookie", "session=s")
		for k, v := range header {
			r.Header.Set(k, v)
		}
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	count := func() int {
		var n int
		require.NoError(t, h.store.DB.Get(&n, `SELECT (SELECT count(*) FROM hosting_user_pins)+(SELECT count(*) FROM hosting_user_recents)`))
		return n
	}
	writes := placesRoutes("project", p.ID)[1:]
	for _, route := range writes {
		for name, c := range map[string]struct {
			header map[string]string
			want   int
		}{
			"foreign origin":      {map[string]string{"Origin": "https://evil.example", "Content-Type": "application/json"}, http.StatusForbidden},
			"cross-site fetch":    {map[string]string{"Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}, http.StatusForbidden},
			"same-site fetch":     {map[string]string{"Sec-Fetch-Site": "same-site", "Content-Type": "application/json"}, http.StatusForbidden},
			"form post":           {map[string]string{"Origin": "http://example.com", "Content-Type": "application/x-www-form-urlencoded"}, http.StatusUnsupportedMediaType},
			"simple request type": {map[string]string{"Content-Type": "text/plain"}, http.StatusUnsupportedMediaType},
		} {
			code, body := send(route.method, route.path, c.header)
			require.Equal(t, c.want, code, "%s %s %s: %s", name, route.method, route.path, body)
		}
	}
	require.Zero(t, count(), "a refused request writes nothing")
	console := map[string]string{"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}
	for _, route := range writes {
		code, body := send(route.method, route.path, console)
		require.Equal(t, http.StatusNoContent, code, "%s %s: %s", route.method, route.path, body)
	}
	require.Equal(t, 1, count(), "the recent stays; the pin was added and removed")
}

type placesAnswer struct {
	Status       int    `json:"status"`
	ContentType  string `json:"contentType"`
	CacheControl string `json:"cacheControl"`
	Body         string `json:"body"`
}

// The console decides what happens to a person's browser copy from these
// answers. Its tests replay this file, so it must be what the gateway says.
func TestHostingPlacesAnswersMatchConsoleFixture(t *testing.T) {
	raw, err := os.ReadFile("../../apps/admin/src/components/deployments-live/places-answers.json")
	require.NoError(t, err)
	var want map[string]placesAnswer
	require.NoError(t, json.Unmarshal(raw, &want))

	both := projects.Instances{"one": {}, "two": {}}
	h := deploymentsFixture(t, both, hostingDeployments{instances: both, personal: projects.Instances{"one": {}}})
	p := h.create(t, "one")
	q := h.create(t, "two")
	owner := deploymentsLogin(t, 0, "one", "person")
	put := func(ctx context.Context, path string) placesAnswer {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodPut, placesRoot+path, nil))
		return placesAnswer{w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"), w.Body.String()}
	}
	got := map[string]placesAnswer{"stored": put(owner, "/pins/project/"+p.ID), "gone": put(owner, "/pins/project/nope"),
		"off": put(deploymentsLogin(t, 0, "two", "person"), "/pins/project/"+q.ID)}
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(owner, http.MethodPut, placesRoot+"/pins/project/"+p.ID, nil)
	r.Header.Set("X-Everstack-For", "someone-else")
	h.ServeHTTP(w, r)
	got["other"] = placesAnswer{w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"), w.Body.String()}
	require.Equal(t, got["gone"], put(owner, "/recents/project/nope"))
	require.Equal(t, got["stored"], put(owner, "/recents/project/"+p.ID))
	for i := range scopes.PinsMax {
		id := fmt.Sprintf("extra-%d", i)
		extra, err := h.store.Create(t.Context(), "one", "user", id, id)
		require.NoError(t, err)
		got["full"] = put(owner, "/pins/project/"+extra.ID)
	}
	_, err = h.store.DB.Exec(`ALTER TABLE hosting_user_pins RENAME TO hosting_user_pins_away`)
	require.NoError(t, err)
	got["unavailable"] = put(owner, "/pins/project/"+p.ID)
	require.Equal(t, want, got)
}

// signedIn is a person as a gateway-local session gives one: the id the
// console's session read answers is not the platform user id their rows are
// kept under.
func signedIn(t *testing.T, tenant, session, platform string) context.Context {
	ctx := withDecision(t, deploymentsLogin(t, 0, tenant, platform), func(d *entryaccess.Decision) { d.UserID = session })
	return contextkeys.WithUserID(ctx, session)
}

// A page says which person it was drawn for. The gateway compares that with
// the verified caller before anything else is decided and refuses anyone
// else with 409, writing nothing. Without the header nothing changes.
func TestHostingPersonalWritesAreForThePersonThePageShows(t *testing.T) {
	both := projects.Instances{"one": {}, "two": {}}
	h := deploymentsFixture(t, both, hostingDeployments{instances: both, personal: both})
	p := h.create(t, "one")
	ada := signedIn(t, "one", "ada-session", "ada-platform")
	send := func(ctx context.Context, method, path string, meant ...string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(ctx, method, path, nil)
		for _, v := range meant {
			r.Header.Add("X-Everstack-For", v)
		}
		h.ServeHTTP(w, r)
		return w
	}
	rows := func() [3]int {
		var n [3]int
		for i, table := range []string{"hosting_user_pins", "hosting_user_recents", "hosting_user_visits"} {
			require.NoError(t, h.store.DB.Get(&n[i], `SELECT count(*) FROM `+table))
		}
		return n
	}
	// The answer repeats who it was checked for, only when asked.
	require.JSONEq(t, `{"pins":[],"recents":[]}`, send(ada, http.MethodGet, placesRoot).Body.String())
	lists := send(ada, http.MethodGet, placesRoot, "ada-session")
	require.JSONEq(t, `{"person":"ada-session","pins":[],"recents":[]}`, lists.Body.String())

	routes := append(placesRoutes("project", p.ID), struct{ method, path string }{http.MethodPost, deploymentsVisit})
	for name, tc := range map[string]struct {
		meant []string
		want  int
	}{
		"someone else":                       {[]string{"bob-session"}, http.StatusConflict},
		"another instance's person":          {[]string{"carol-session"}, http.StatusConflict},
		"the same person's platform id":      {[]string{"ada-platform"}, http.StatusConflict},
		"another case":                       {[]string{"Ada-session"}, http.StatusConflict},
		"empty":                              {[]string{""}, http.StatusBadRequest},
		"spaces":                             {[]string{"ada session"}, http.StatusBadRequest},
		"a list":                             {[]string{"ada-session, bob-session"}, http.StatusBadRequest},
		"twice":                              {[]string{"ada-session", "ada-session"}, http.StatusBadRequest},
		"twice, the second for someone else": {[]string{"ada-session", "bob-session"}, http.StatusBadRequest},
		"longer than any id":                 {[]string{strings.Repeat("a", 256)}, http.StatusBadRequest},
	} {
		for _, route := range routes {
			w := send(ada, route.method, route.path, tc.meant...)
			require.Equal(t, tc.want, w.Code, "%s: %s %s", name, route.method, route.path)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			for _, secret := range []string{"ada-session", "ada-platform", p.ID, "Shop"} {
				require.NotContains(t, w.Body.String(), secret, "%s: %s %s", name, route.method, route.path)
			}
		}
		// Said before the reference is looked at: a missing thing, a kind
		// that does not exist and a readable thing are one answer.
		for _, ref := range []string{"project/nope", "agent/x"} {
			require.Equal(t, tc.want, send(ada, http.MethodPut, placesRoot+"/pins/"+ref, tc.meant...).Code, name)
		}
		require.Equal(t, [3]int{}, rows(), name)
	}

	// Meant for the caller, or saying nothing, each is served.
	for _, meant := range [][]string{{"ada-session"}, nil} {
		for _, route := range routes {
			w := send(ada, route.method, route.path, meant...)
			require.Contains(t, []int{http.StatusOK, http.StatusNoContent}, w.Code, "%v: %s %s: %s", meant, route.method, route.path, w.Body.String())
		}
	}
	require.Equal(t, [3]int{0, 1, 1}, rows())

	// A star, then someone else signs in: their cookie neither adds to
	// their own list nor takes from hers, and a person of another instance
	// is no different.
	require.Equal(t, http.StatusNoContent, send(ada, http.MethodPut, placesRoot+"/pins/project/"+p.ID, "ada-session").Code)
	for _, other := range []context.Context{signedIn(t, "one", "bob-session", "bob-platform"), signedIn(t, "two", "carol-session", "carol-platform")} {
		for _, route := range routes {
			require.Equal(t, http.StatusConflict, send(other, route.method, route.path, "ada-session").Code, "%s %s", route.method, route.path)
		}
	}
	require.Equal(t, [3]int{1, 1, 1}, rows())
	var owner string
	require.NoError(t, h.store.DB.Get(&owner, `SELECT platform_user_id FROM hosting_user_pins`))
	require.Equal(t, "ada-platform", owner, "the header is compared, never stored")
}

// The header changes nothing where the routes do not exist: an instance
// outside the sets answers as for an unknown path.
func TestHostingPersonalHeaderKeepsMastersNotFound(t *testing.T) {
	both := projects.Instances{"one": {}, "two": {}}
	h := deploymentsFixture(t, both, hostingDeployments{instances: projects.Instances{"one": {}}, personal: projects.Instances{"one": {}}})
	two := deploymentsLogin(t, 0, "two", "person")
	master := httptest.NewRecorder()
	h.ServeHTTP(master, httptest.NewRequestWithContext(two, http.MethodGet, hostingRoot+"/scopes/never-registered", nil))
	for _, route := range append(placesRoutes("project", "p"), struct{ method, path string }{http.MethodPost, deploymentsVisit}) {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(two, route.method, route.path, nil)
		r.Header.Set("X-Everstack-For", "someone-else")
		h.ServeHTTP(w, r)
		require.Equal(t, master.Code, w.Code)
		require.Equal(t, master.Body.String(), w.Body.String())
		require.Equal(t, master.Header(), w.Header())
	}
}

// On a managed gateway the session read answers the gateway's own user id
// while the platform cookie beside it decides hosting requests under the
// platform id. Both are one person, joined by the local account's stored
// cloud identity, and nobody else's local id passes for them.
func TestHostingPersonalKnowsThePersonByTheirLocalAccount(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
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
	other := uuid.NewString()
	platform.Exec(t, `INSERT INTO everstack.users(id,external_id,email) VALUES($1,$2,$3)`, other, "ext-"+other, other+"@example.test")
	token := platform.LegacySession(t)

	set := projects.Instances{instance.String(): {}}
	h := deploymentsFixture(t, set, hostingDeployments{instances: set, personal: set})
	h.store.Accounts = platform.DB
	pgscratch.MustExec(t, h.store.DB, `CREATE TABLE IF NOT EXISTS everstack.users (LIKE users)`)
	local := func(identity any) string {
		id := uuid.NewString()
		_, err := h.store.DB.Exec(`INSERT INTO everstack.users(id,external_id,email,created_at,updated_at) VALUES($1,$2,$3,now(),now())`, id, identity, id+"@example.test")
		require.NoError(t, err)
		return id
	}
	me := platform.UserID.String()
	// The two forms a cloud sign-in stores: the platform id, or the older
	// external id.
	mine, legacy := local(me), local("ext-"+me)
	theirs, alone, unknown := local(other), local(nil), local("ext-nobody")

	db := func() *sqlx.DB { return platform.DB }
	router := cookieSessionAuthMiddleware(db, db)(h.Handler)
	send := func(method, path, meant string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, nil)
		r.AddCookie(&http.Cookie{Name: "everstack_session", Value: token})
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		if meant != "" {
			r.Header.Set("X-Everstack-For", meant)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	visits := func() (n int) {
		require.NoError(t, h.store.DB.Get(&n, `SELECT count(*) FROM hosting_user_visits`))
		return n
	}
	for name, id := range map[string]string{"someone else": theirs, "no cloud identity": alone, "an unknown identity": unknown, "no account": uuid.NewString(),
		"someone else's platform id": other, "an id in another form": strings.ToUpper(mine)} {
		for _, route := range []struct{ method, path string }{{http.MethodGet, placesRoot}, {http.MethodPost, deploymentsVisit}} {
			w := send(route.method, route.path, id)
			require.Equal(t, http.StatusConflict, w.Code, "%s: %s %s", name, route.path, w.Body.String())
			require.NotContains(t, w.Body.String(), me)
		}
	}
	require.Zero(t, visits())
	for _, id := range []string{me, mine, legacy} {
		w := send(http.MethodGet, placesRoot, id)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.JSONEq(t, `{"person":"`+id+`","pins":[],"recents":[]}`, w.Body.String())
		require.Equal(t, http.StatusOK, send(http.MethodPost, deploymentsVisit, id).Code)
	}
	var key string
	require.NoError(t, h.store.DB.Get(&key, `SELECT platform_user_id FROM hosting_user_visits`))
	require.Equal(t, me, key, "one person, one row, under the platform id")

	// A lookup that fails says nothing about the person, and writes nothing.
	pgscratch.MustExec(t, h.store.DB, `DELETE FROM hosting_user_visits; DROP TABLE everstack.users`)
	require.Equal(t, http.StatusServiceUnavailable, send(http.MethodPost, deploymentsVisit, mine).Code)
	require.Equal(t, http.StatusServiceUnavailable, send(http.MethodGet, placesRoot, mine).Code)
	require.Zero(t, visits())
}
