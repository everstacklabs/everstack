package serve

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/stretchr/testify/require"
)

func TestHostingDeploymentsPagesFromEnv(t *testing.T) {
	scoped := projects.Instances{"one": {}, "two": {}, "three": {}}
	for _, tc := range []struct {
		name, nav, pages, ids string
		want                  []string
		err                   bool
	}{
		{name: "unset", nav: "one,two", ids: "one"},
		{name: "off", nav: "one,two", pages: "false", ids: "one"},
		{name: "nav off", pages: "true", ids: "one"},
		{name: "listed", nav: "one,two", pages: "true", ids: "one", want: []string{"one"}},
		{name: "outside nav ignored", nav: "one,two", pages: "true", ids: "one,three", want: []string{"one"}},
		{name: "only outside nav", nav: "one,two", pages: "true", ids: "three"},
		{name: "empty", nav: "one,two", pages: "true", err: true},
		{name: "wildcard", nav: "one,two", pages: "true", ids: "*", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_NAV_ENABLED", map[bool]string{true: "true"}[tc.nav != ""])
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_NAV_INSTANCES", tc.nav)
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_PAGES_ENABLED", tc.pages)
			t.Setenv("EVS_HOSTING_DEPLOYMENTS_PAGES_INSTANCES", tc.ids)
			got, err := hostingDeploymentsFromEnv(scoped)
			if tc.err {
				require.ErrorIs(t, err, errHostingDeploymentsPages)
				require.Empty(t, got.instances)
				require.Empty(t, got.pages)
				return
			}
			require.NoError(t, err)
			if tc.want == nil {
				require.Empty(t, got.pages)
				return
			}
			require.Equal(t, tc.want, got.pages.IDs())
		})
	}
}

// Without the pages switch, and for every instance outside its list, the
// capability response has no deployments_pages key: the console keeps the
// pages it had. Inside the list it is on for a person, never for an agent.
func TestHostingDeploymentsPagesCapability(t *testing.T) {
	scoped := projects.Instances{"one": {}, "two": {}}
	navOnly := deploymentsFixture(t, scoped, hostingDeployments{instances: scoped})
	on := deploymentsFixture(t, scoped, hostingDeployments{instances: scoped, pages: projects.Instances{"one": {}}})
	for _, h := range []*hostingHTTP{navOnly, on} {
		for _, tenant := range []string{"one", "two"} {
			h.create(t, tenant)
		}
	}
	for _, caller := range []int{0, 3} {
		for _, tenant := range []string{"one", "two", "unlisted"} {
			ctx := deploymentsLogin(t, caller, tenant, "person")
			caps := navOnly.call(t, ctx, http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)
			require.NotContains(t, caps, "deployments_pages")
			if tenant != "one" {
				caps = on.call(t, ctx, http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)
				require.NotContains(t, caps, "deployments_pages", "tenant=%s", tenant)
			}
		}
	}
	var flags map[string]bool
	require.NoError(t, json.Unmarshal([]byte(on.call(t, deploymentsLogin(t, 0, "one", "person"), http.MethodGet,
		hostingRoot+"/capabilities", "", http.StatusOK)), &flags))
	require.True(t, flags["deployments_nav"])
	require.True(t, flags["deployments_pages"])
	require.NoError(t, json.Unmarshal([]byte(on.call(t, contextkeys.WithAgentHop(deploymentsLogin(t, 0, "one", "person"), 1),
		http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)), &flags))
	require.False(t, flags["deployments_pages"], "an agent never gets the pages")
}

// The overview names a card's environment by id only where the pages are
// on, so an instance with the nav alone gets the exact wire it had.
func TestHostingDeploymentsOverviewEnvironmentIDOnlyWithPages(t *testing.T) {
	scoped := projects.Instances{"one": {}, "two": {}}
	for _, tc := range []struct {
		name  string
		pages projects.Instances
		want  bool
	}{
		{name: "nav only", want: false},
		{name: "pages", pages: projects.Instances{"one": {}}, want: true},
		{name: "pages elsewhere", pages: projects.Instances{"two": {}}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := deploymentsFixture(t, scoped, hostingDeployments{instances: scoped, pages: tc.pages})
			p := h.create(t, "one")
			h.place(t, "one", p)
			body := h.call(t, deploymentsLogin(t, 0, "one", "person"), http.MethodGet, deploymentsOverview, "", http.StatusOK)
			require.Contains(t, body, "one-main")
			require.Equal(t, tc.want, json.Valid([]byte(body)) && containsKey(body, "environment_id"), body)
		})
	}
}

func containsKey(body, key string) bool {
	var v struct {
		Cards []struct {
			Thing map[string]any `json:"thing"`
		} `json:"cards"`
	}
	if json.Unmarshal([]byte(body), &v) != nil {
		return false
	}
	for _, c := range v.Cards {
		if _, ok := c.Thing[key]; ok {
			return true
		}
	}
	return false
}
