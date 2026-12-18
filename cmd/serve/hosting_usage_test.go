package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jackc/pgx/v5"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestHostingUsageInstancesFromEnv(t *testing.T) {
	allowed := projects.Instances{"one": {}, "two": {}}
	for _, tc := range []struct {
		name, enabled, ids, canary string
		// Standby and recovery gateways run without app workers.
		standby bool
		allowed projects.Instances
		want    []string
		err     string
	}{
		{name: "unset", ids: "one", allowed: allowed},
		{name: "off", enabled: "false", ids: "one", allowed: allowed},
		{name: "projects off", enabled: "true", ids: "one"},
		{name: "listed", enabled: "true", ids: " one ,", allowed: allowed, want: []string{"one"}},
		{name: "both", enabled: "true", ids: "two,one", allowed: allowed, want: []string{"one", "two"}},
		{name: "empty", enabled: "true", allowed: allowed, err: "EVS_HOSTING_USAGE_INSTANCES"},
		{name: "wildcard", enabled: "true", ids: "*", allowed: allowed, err: "EVS_HOSTING_USAGE_INSTANCES"},
		{name: "outside projects", enabled: "true", ids: "one,three", allowed: allowed, err: "subset"},
		{name: "canary listed", enabled: "true", ids: "one,two", canary: "two", allowed: allowed, want: []string{"two"}},
		{name: "canary unlisted", enabled: "true", ids: "one", canary: "two", allowed: allowed},
		{name: "standby", enabled: "true", ids: "one,two", standby: true, allowed: allowed},
		{name: "standby never fails startup", enabled: "true", ids: "*", standby: true, allowed: allowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("EVS_HOSTING_USAGE_ENABLED", tc.enabled)
			t.Setenv("EVS_HOSTING_USAGE_INSTANCES", tc.ids)
			t.Setenv("EVS_SANDBOX_APPS_CANARY_TENANT", tc.canary)
			t.Setenv("EVS_SANDBOX_APP_WORKERS_ENABLED", map[bool]string{false: "true", true: ""}[tc.standby])
			got, err := hostingUsageInstancesFromEnv(tc.allowed)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				require.Nil(t, got)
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
}

// The default gateway, and every instance outside the usage list on a
// gateway with the gate on, must answer exactly as master does.
func TestHostingUsageGateOffMatchesMaster(t *testing.T) {
	off := hostingFixture(t)
	// Production always loads the price book with Hosting projects.
	off.server.HostingPrices = pricing.NewCache(off.store.DB)
	require.NoError(t, off.server.HostingPrices.Reload(t.Context()))
	require.Nil(t, off.stopUsage)
	require.Empty(t, off.apps.Observers)
	require.Empty(t, off.store.Membership)
	require.False(t, off.manager.HasAllocationObserver())
	require.False(t, off.server.HostingUsageEnabled("one"))

	on := hostingFixtureWithUsage(t, nil, nil, projects.Instances{"one": {}})
	require.NotNil(t, on.stopUsage)
	require.Len(t, on.apps.Observers, 1)
	require.Len(t, on.store.Membership, 1)
	require.Same(t, on.apps.Observers[0], on.store.Membership[0])
	require.True(t, on.manager.HasAllocationObserver())
	require.True(t, on.server.HostingUsageEnabled("one"))
	require.False(t, on.server.HostingUsageEnabled("two"))

	// Master emitted exactly these keys before usage existed.
	masterKeys := []string{"can_change_production", "can_delete", "can_place", "can_write", "enabled", "hosting_redesign", "show_prices"}
	paths := []string{hostingRoot + "/usage", projectRoot + "/p/usage", projectRoot + "/p/usage?rows=none&month=2026-12"}
	for _, caller := range hostingCallers {
		for _, tenant := range []string{"one", "two", "unlisted"} {
			t.Run(caller.name+"/"+tenant, func(t *testing.T) {
				ctx := caller.context(t.Context(), tenant)
				for _, path := range paths {
					got := off.call(t, ctx, http.MethodGet, path, "", http.StatusNotFound)
					require.Equal(t, "404 page not found\n", got)
					if tenant != "one" {
						require.Equal(t, got, on.call(t, ctx, http.MethodGet, path, "", http.StatusNotFound))
					}
				}
				if !caller.read || tenant == "unlisted" {
					return
				}
				master := off.call(t, ctx, http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)
				var keys map[string]bool
				require.NoError(t, json.Unmarshal([]byte(master), &keys))
				require.ElementsMatch(t, masterKeys, mapKeys(keys))
				gated := on.call(t, ctx, http.MethodGet, hostingRoot+"/capabilities", "", http.StatusOK)
				if tenant == "two" {
					require.JSONEq(t, master, gated)
					return
				}
				var withUsage map[string]bool
				require.NoError(t, json.Unmarshal([]byte(gated), &withUsage))
				require.True(t, withUsage["usage"])
				delete(withUsage, "usage")
				require.Equal(t, keys, withUsage)
			})
		}
	}
}

// With the gate on, both routes reach the shared ledger through the real
// raw permission wrapper and verified-tenant authentication.
func TestHostingUsageGateOnServesListedInstance(t *testing.T) {
	h := hostingFixtureWithUsage(t, nil, nil, projects.Instances{"one": {}, "two": {}})
	owner := hostingCallers[0].context(t.Context(), "one")
	home := h.call(t, owner, http.MethodGet, hostingRoot+"/usage", "", http.StatusOK)
	var snapshot struct {
		Month    string            `json:"month"`
		Revision string            `json:"revision"`
		Projects []json.RawMessage `json:"projects"`
	}
	require.NoError(t, json.Unmarshal([]byte(home), &snapshot))
	require.Regexp(t, `^\d{4}-\d{2}$`, snapshot.Month)
	require.Len(t, snapshot.Revision, 64)
	require.NotNil(t, snapshot.Projects)
	// A missing project looks like a foreign one.
	h.call(t, owner, http.MethodGet, projectRoot+"/absent/usage", "", http.StatusNotFound)
	// API keys cannot read usage, and query errors are rejected.
	h.call(t, hostingCallers[4].context(t.Context(), "one"), http.MethodGet, hostingRoot+"/usage", "", http.StatusForbidden)
	h.call(t, owner, http.MethodGet, hostingRoot+"/usage?month=2026-12", "", http.StatusBadRequest)
	// A placement written over HTTP reaches the same ledger the reader uses.
	p := h.create(t, "one")
	h.call(t, owner, http.MethodPost, projectRoot+"/"+p.ID+"/environments/"+p.ProductionID+"/placements",
		`{"name":"Web","slug":"web","sandbox_id":"one-main","revision":1}`, http.StatusOK)
	var bindings int
	require.NoError(t, h.store.DB.Get(&bindings, `SELECT count(*) FROM hosting_usage_bindings`))
	require.Positive(t, bindings)
	detail := h.call(t, owner, http.MethodGet, projectRoot+"/"+p.ID+"/usage", "", http.StatusOK)
	require.Contains(t, detail, `"project_id":"`+p.ID+`"`)
	require.Contains(t, detail, p.ProductionID)
	require.Contains(t, home, `"projects"`)
	// Another listed tenant cannot see the project: it looks missing.
	other := hostingCallers[0].context(t.Context(), "two")
	h.call(t, other, http.MethodGet, projectRoot+"/"+p.ID+"/usage", "", http.StatusNotFound)
	require.NotContains(t, h.call(t, other, http.MethodGet, hostingRoot+"/usage", "", http.StatusOK), p.ID)
	// The worker stops and joins when shutdown runs, and stopping twice is safe.
	require.NoError(t, h.stopUsage(t.Context()))
	require.NoError(t, h.stopUsage(t.Context()))
}

func mapKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

// statementLog records the SQL text of every statement a pool runs while on.
type statementLog struct {
	mu  sync.Mutex
	on  bool
	sql []string
}

func (l *statementLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.on {
		l.sql = append(l.sql, strings.Join(strings.Fields(d.SQL), " "))
	}
	return ctx
}

func (*statementLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (l *statementLog) record(run func()) []string {
	l.mu.Lock()
	l.on, l.sql = true, nil
	l.mu.Unlock()
	run()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.on = false
	return l.sql
}

// With usage on for one instance, every other Hosting instance must run the
// exact statements master runs: no savepoint, timestamp or placement lookup
// for the ledger. The control run proves the log sees the ledger's work.
func TestHostingUsageAddsNoStatementsForUnlistedTenant(t *testing.T) {
	traced := func(usage projects.Instances) (*hostingHTTP, *statementLog) {
		log := &statementLog{}
		h := hostingFixtureOn(t, nil, nil, usage, func(db *sqlx.DB) *sqlx.DB { return pgscratch.Reopen(t, db, log) })
		if h.server.HostingPrices == nil {
			h.server.HostingPrices = pricing.NewCache(h.store.DB)
			require.NoError(t, h.server.HostingPrices.Reload(t.Context()))
		}
		// The worker shares the pool. Placement hooks run in the writer.
		if h.stopUsage != nil {
			require.NoError(t, h.stopUsage(t.Context()))
		}
		return h, log
	}
	lifecycle := func(h *hostingHTTP, tenant string) func() {
		return func() {
			p := h.create(t, tenant)
			placed := h.place(t, tenant, p)
			out, err := h.store.Remove(t.Context(), tenant, p.ID, p.ProductionID, placed.ComponentID, projects.Removal{Revision: placed.Revision})
			require.NoError(t, err)
			require.NoError(t, h.store.Delete(t.Context(), tenant, p.ID, projects.Removal{Revision: out.Revision}))
		}
	}
	off, offLog := traced(nil)
	on, onLog := traced(projects.Instances{"one": {}})
	require.Len(t, on.store.Membership, 1)
	master := offLog.record(lifecycle(off, "two"))
	gated := onLog.record(lifecycle(on, "two"))
	require.NotEmpty(t, master)
	require.Equal(t, master, gated, "an unlisted tenant runs exactly master's statements")
	for _, statement := range gated {
		require.NotContains(t, statement, "evs_membership_hook")
		require.NotContains(t, statement, "hosting_usage_")
	}
	listed := onLog.record(lifecycle(on, "one"))
	require.Contains(t, listed, "SAVEPOINT evs_membership_hook")
	require.Greater(t, len(listed), len(master))
}
