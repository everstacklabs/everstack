package serve

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/stretchr/testify/require"
)

const disabledHosting = `{"hosting_redesign":false,"enabled":false,"can_write":false,"can_place":false,"can_delete":false,"can_change_production":false}`

func TestHostingRedesignRequiresRead(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
	h := hostingFixture(t)
	const path = hostingRoot + "/capabilities"
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), "one"), "user"))
	h.call(t, t.Context(), "GET", path, "", 401)
	for _, c := range []context.Context{
		ctx,
		entryaccess.WithDecision(ctx, entryaccess.Decision{UserID: "user", InstanceID: "one", Role: "owner", Mode: entryaccess.Enforce, Allowed: true, Known: true}),
		entryaccess.WithDecision(ctx, entryaccess.Decision{UserID: "user", InstanceID: "two", Role: "owner", Mode: entryaccess.Enforce, Allowed: true, Known: true}),
	} {
		require.JSONEq(t, disabledHosting, h.call(t, c, "GET", path, "", 200))
	}
	require.Contains(t, h.call(t, hostingCallers[3].context(t.Context(), "one"), "GET", path, "", 200), `"hosting_redesign":true`)
}

func TestUnlistedHostingEndpoints(t *testing.T) {
	h := hostingFixture(t)
	delete(h.store.Instances, "one")
	h.store.Instances["other"] = struct{}{} // The forged header sent by h.call must never opt in.
	h.store.DB = nil
	const catalog = "/v1/sandbox/app-services"
	const release = "/v1/sandbox/instances/one-main/app/releases/absent"
	const placements = projectRoot + "/p/environments/e/placements"
	routes := []struct{ method, path string }{
		{"GET", hostingRoot + "/prices"}, {"GET", hostingRoot + "/usage"}, {"GET", projectRoot + "/p/usage?month=2026-12"},
		{"GET", projectRoot}, {"POST", projectRoot}, {"PATCH", projectRoot + "/p"}, {"DELETE", projectRoot + "/p"},
		{"GET", projectRoot + "/shop/environments/production"}, {"POST", placements}, {"DELETE", placements + "/component"},
		{"GET", hostingRoot + "/unplaced"}, {"GET", release + "/preview"}, {"GET", release + "/icon"},
		{"POST", catalog + "/id/probe"}, {"POST", catalog + "/id/inspect"}, {"GET", catalog + "/id/connect"},
		{"GET", catalog + "?connections=1"},
	}
	for _, caller := range hostingCallers {
		ctx := caller.context(t.Context(), "one")
		if caller.read {
			t.Run(caller.name+"/capabilities", func(t *testing.T) {
				require.JSONEq(t, disabledHosting, h.call(t, ctx, http.MethodGet, hostingRoot+"/capabilities", "", 200))
			})
		}
		for _, route := range routes {
			t.Run(caller.name+"/"+route.method+route.path, func(t *testing.T) {
				body := ""
				if route.method != "GET" {
					body = "bad JSON"
				}
				got := h.call(t, ctx, route.method, route.path, body, 404, "Cookie", "session=unused", "Origin", "https://other.test")
				require.Equal(t, "404 page not found\n", got)
			})
		}
	}
	for _, caller := range []hostingCaller{hostingCallers[0], hostingCallers[5]} {
		ctx := caller.context(t.Context(), "one")
		got := h.call(t, ctx, http.MethodGet, catalog, "", 200)
		require.Contains(t, got, `"can_link"`)
		require.NotContains(t, got, "can_connect")
		require.NotContains(t, h.call(t, ctx, http.MethodGet, hostingApp+"?capabilities=1", "", 200), "workers")
		for _, v := range []string{"true", "false", "null"} {
			require.Contains(t, h.call(t, ctx, "POST", hostingApp, strings.Replace(`{"public":true,"port":3000,"worker":V}`, "V", v, 1), 400), "invalid app deployment")
		}
	}
}

func TestListedDatabaseCatalog(t *testing.T) {
	h := hostingFixture(t)
	ctx := hostingCallers[5].context(t.Context(), "one")
	for _, suffix := range []string{"", "?connections=1"} {
		got := h.call(t, ctx, "GET", "/v1/sandbox/app-services"+suffix, "", 200)
		require.Contains(t, got, `"can_connect":true`)
	}
}
