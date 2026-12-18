package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

const (
	deploymentsVisit    = hostingRoot + "/me/visit"
	deploymentsOverview = hostingRoot + "/scopes/overview"
	deploymentsNav      = hostingRoot + "/scopes/nav"
)

var deploymentsRoutes = []struct{ method, path string }{
	{http.MethodPost, deploymentsVisit},
	{http.MethodGet, deploymentsOverview},
	{http.MethodGet, deploymentsNav},
}

func TestHostingDeploymentsFromEnv(t *testing.T) {
	scoped := projects.Instances{"one": {}, "two": {}}
	for _, tc := range []struct {
		name, enabled, ids, live string
		scoped                   projects.Instances
		want                     []string
		rulesLive                bool
		err                      bool
	}{
		{name: "unset", ids: "one", scoped: scoped},
		{name: "off", enabled: "false", ids: "one", scoped: scoped},
		{name: "scopes off", enabled: "true", ids: "one"},
		{name: "listed", enabled: "true", ids: "one", scoped: scoped, want: []string{"one"}},
		{name: "live rules", enabled: "true", ids: "one", live: "true", scoped: scoped, want: []string{"one"}, rulesLive: true},
		{name: "outside scopes ignored", enabled: "true", ids: "one,three", scoped: scoped, want: []string{"one"}},
		{name: "only outside", enabled: "true", ids: "three", scoped: scoped},
		{name: "empty", enabled: "true", scoped: scoped, err: true},
		{name: "wildcard", enabled: "true", ids: "*", scoped: scoped, err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_NAV_ENABLED", tc.enabled)
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_NAV_INSTANCES", tc.ids)
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_RULES_LIVE", tc.live)
			got, err := hostingDeploymentsFromEnv(tc.scoped)
			if tc.err {
				require.ErrorIs(t, err, errHostingDeploymentsInstances)
				require.Empty(t, got.instances)
				return
			}
			require.NoError(t, err)
			if tc.want == nil {
				require.Empty(t, got.instances)
				require.False(t, got.rulesLive)
				return
			}
			require.Equal(t, tc.want, got.instances.IDs())
			require.Equal(t, tc.rulesLive, got.rulesLive)
		})
	}
}

// deploymentsLogin is a dashboard person with a platform user id, as the
// entry decision gives one for a signed-in member.
func deploymentsLogin(t *testing.T, i int, tenant, user string) context.Context {
	ctx := hostingCallers[i].context(t.Context(), tenant)
	if d, ok := entryaccess.RequestDecision(ctx); ok {
		d.PlatformUserID = user
		return entryaccess.WithDecision(ctx, d)
	}
	return ctx
}

func deploymentsFixture(t *testing.T, scoped projects.Instances, nav hostingDeployments) *hostingHTTP {
	fixtureDeployments = nav
	t.Cleanup(func() { fixtureDeployments = hostingDeployments{} })
	return hostingFixtureScoped(t, nil, nil, nil, scoped, nil)
}

// Without the nav switch, and for every instance outside its list, the
// routes answer exactly as a path that was never registered, and the
// capability response has no deployments_nav key.
func TestHostingDeploymentsGateOffMatchesMaster(t *testing.T) {
	off := hostingFixture(t)
	scopedOnly := deploymentsFixture(t, projects.Instances{"one": {}, "two": {}}, hostingDeployments{})
	on := deploymentsFixture(t, projects.Instances{"one": {}, "two": {}}, hostingDeployments{instances: projects.Instances{"one": {}}})
	for _, h := range []*hostingHTTP{off, scopedOnly, on} {
		for _, tenant := range []string{"one", "two"} {
			h.create(t, tenant)
		}
	}
	for _, caller := range []int{0, 3, 4} {
		for _, tenant := range []string{"one", "two", "unlisted"} {
			ctx := deploymentsLogin(t, caller, tenant, "person")
			master := answer(off, ctx, http.MethodGet, hostingRoot+"/scopes/never-registered")
			require.Equal(t, http.StatusNotFound, master.Code)
			for _, route := range deploymentsRoutes {
				require.Equal(t, master, answer(off, ctx, route.method, route.path), route.path)
				require.Equal(t, master, answer(scopedOnly, ctx, route.method, route.path), route.path)
				if tenant != "one" {
					// Status, body and every header, as for the gates above.
					require.Equal(t, master, answer(on, ctx, route.method, route.path), "%s caller=%d tenant=%s", route.path, caller, tenant)
				}
			}
			for _, h := range []*hostingHTTP{off, scopedOnly} {
				if caller == 4 {
					continue
				}
				caps := h.call(t, ctx, http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)
				require.NotContains(t, caps, "deployments_nav")
			}
		}
	}
	// The capability is on for a person in the listed instance only.
	var flags map[string]bool
	require.NoError(t, json.Unmarshal([]byte(on.call(t, deploymentsLogin(t, 0, "one", "person"), http.MethodGet,
		hostingRoot+"/capabilities", "", http.StatusOK)), &flags))
	require.True(t, flags["deployments_nav"])
	two := on.call(t, deploymentsLogin(t, 0, "two", "person"), http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)
	require.NotContains(t, two, "deployments_nav")
	require.NoError(t, json.Unmarshal([]byte(on.call(t, contextkeys.WithAgentHop(deploymentsLogin(t, 0, "one", "person"), 1),
		http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)), &flags))
	require.False(t, flags["deployments_nav"], "an agent never gets the nav")
}

func TestHostingDeploymentsRoutes(t *testing.T) {
	h := deploymentsFixture(t, projects.Instances{"one": {}, "two": {}}, hostingDeployments{instances: projects.Instances{"one": {}, "two": {}}})
	p := h.create(t, "one")
	h.place(t, "one", p)
	foreign := h.create(t, "two")
	h.place(t, "two", foreign)
	owner := deploymentsLogin(t, 0, "one", "person")

	call := func(ctx context.Context, method, path string, want int) (string, http.Header) {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(ctx, method, path, nil)
		h.ServeHTTP(w, r)
		require.Equal(t, want, w.Code, "%s %s: %s", method, path, w.Body.String())
		return w.Body.String(), w.Header()
	}
	body, header := call(owner, http.MethodPost, deploymentsVisit, http.StatusOK)
	require.Equal(t, "no-store", header.Get("Cache-Control"))
	require.JSONEq(t, `{"last_visit":null}`, body)

	body, header = call(owner, http.MethodGet, deploymentsOverview, http.StatusOK)
	require.Equal(t, "no-store", header.Get("Cache-Control"))
	var overview struct {
		Cards []struct {
			Group string `json:"group"`
			Thing struct {
				Kind, ID, Name string
			} `json:"thing"`
		} `json:"cards"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &overview))
	require.NotEmpty(t, overview.Cards)
	require.Contains(t, body, "one-main")
	require.NotContains(t, body, "two-main", "never another instance's things")
	require.NotContains(t, body, foreign.ID)

	body, _ = call(owner, http.MethodGet, deploymentsNav, http.StatusOK)
	var nav struct {
		Items map[string]struct {
			Count int `json:"count"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &nav))
	require.Equal(t, 1, nav.Items["projects"].Count)

	// A viewer reads; an API key, an agent hop, an agent sandbox and a
	// session without a platform user are refused before any lookup.
	call(deploymentsLogin(t, 3, "one", "viewer"), http.MethodGet, deploymentsOverview, http.StatusOK)
	for name, ctx := range map[string]context.Context{
		"key":           hostingCallers[4].context(t.Context(), "one"),
		"agent hop":     contextkeys.WithAgentHop(owner, 1),
		"agent sandbox": sandbox.WithAgentSandbox(owner),
		"no person":     hostingCallers[0].context(t.Context(), "one"),
	} {
		for _, route := range deploymentsRoutes {
			got, _ := call(ctx, route.method, route.path, http.StatusForbidden)
			require.NotContains(t, got, "one-main", name)
		}
	}
	// No request input is accepted: not a body, not a query, except the
	// overview's time range, spelled exactly.
	for _, route := range deploymentsRoutes {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(owner, route.method, route.path, strings.NewReader(`{"person":"x"}`)))
		require.Equal(t, http.StatusBadRequest, w.Code, route.path)
		call(owner, route.method, route.path+"?person=x", http.StatusBadRequest)
		if route.path != deploymentsOverview {
			for _, q := range []string{"window=6h", "window=24h", "window=7d"} {
				call(owner, route.method, route.path+"?"+q, http.StatusBadRequest)
			}
		}
	}
	for _, q := range []string{"window=6h", "window=24h", "window=7d"} {
		body, header := call(owner, http.MethodGet, deploymentsOverview+"?"+q, http.StatusOK)
		require.Equal(t, "no-store", header.Get("Cache-Control"))
		require.Contains(t, body, `"window":"`+strings.TrimPrefix(q, "window=")+`"`)
		require.Contains(t, body, "one-main")
		require.NotContains(t, body, "two-main")
	}
	body, _ = call(owner, http.MethodGet, deploymentsOverview, http.StatusOK)
	require.Contains(t, body, `"window":"24h"`, "no query is the default range")
	for _, q := range []string{
		"window=", "window", "window=1h", "window=6H", "window=24", "window=7days", "window=30d",
		"window=6h&window=7d", "window=6h&person=x", "person=x&window=6h", "window=6h&", "&window=6h",
		"Window=6h", "window%3D6h", "%77indow=6h", "window=6%68", "window=6h;x", "window=6h%00", "window=+6h",
	} {
		call(owner, http.MethodGet, deploymentsOverview+"?"+q, http.StatusBadRequest)
	}
	// A body is refused with a valid range too.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(owner, http.MethodGet, deploymentsOverview+"?window=7d", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, deploymentsVisit},
		{http.MethodPost, deploymentsOverview},
		{http.MethodDelete, deploymentsNav},
	} {
		call(owner, tc.method, tc.path, http.StatusMethodNotAllowed)
	}

	// Visits are per person: another person in the same instance starts fresh.
	body, _ = call(deploymentsLogin(t, 0, "one", "someone-else"), http.MethodPost, deploymentsVisit, http.StatusOK)
	require.JSONEq(t, `{"last_visit":null}`, body)
	var visits int
	require.NoError(t, h.store.DB.GetContext(t.Context(), &visits, `SELECT count(*) FROM hosting_user_visits WHERE tenant_id='one'`))
	require.Equal(t, 2, visits)
}

// N2: the visit is a cookie-authenticated POST, so it carries the console's
// cross-site write guard. A refused request writes no visit.
func TestHostingDeploymentsVisitRefusesCrossSite(t *testing.T) {
	h := deploymentsFixture(t, projects.Instances{"one": {}}, hostingDeployments{instances: projects.Instances{"one": {}}})
	owner := deploymentsLogin(t, 0, "one", "person")
	post := func(header map[string]string, body string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(owner, http.MethodPost, deploymentsVisit, strings.NewReader(body))
		if body == "" {
			r.Body, r.ContentLength = http.NoBody, 0
		}
		r.Header.Set("Cookie", "session=s")
		for k, v := range header {
			r.Header.Set(k, v)
		}
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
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
		code, body := post(c.header, "")
		require.Equal(t, c.want, code, "%s: %s", name, body)
	}
	var visits int
	require.NoError(t, h.store.DB.Get(&visits, `SELECT count(*) FROM hosting_user_visits`))
	require.Zero(t, visits, "a refused request writes no visit")
	// The console's own request: same origin, JSON. No refused request
	// above moved the visit, so this is still the first.
	code, body := post(map[string]string{"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}, "")
	require.Equal(t, http.StatusOK, code, body)
	require.JSONEq(t, `{"last_visit":null}`, body)
	require.NoError(t, h.store.DB.Get(&visits, `SELECT count(*) FROM hosting_user_visits`))
	require.Equal(t, 1, visits)
}
