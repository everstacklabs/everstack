package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	agentsv1 "github.com/everstacklabs/everstack/internal/api/grpc/agents/v1"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func (h *hostingHTTP) productionPool(t *testing.T) {
	t.Helper()
	h.manager.SetProductionPolicy(h.store)
	h.place(t, "one", h.create(t, "one"))
	p, err := h.store.Create(t.Context(), "one", "user", "dev", "Development")
	require.NoError(t, err)
	_, err = h.store.Place(t.Context(), "one", p.ID, p.ProductionID, projects.Placement{Revision: p.Revision, Name: "Dev", Slug: "dev", SandboxID: "one-spare"})
	require.NoError(t, err)
	pgscratch.MustExec(t, h.store.DB, `
UPDATE sandbox_instances SET session_id='session-'||id,name='alias-'||id;
INSERT INTO sandbox_apps(sandbox_id,tenant_id,incarnation,run_id,label,port,health_path,keep_running,published,revision,active_release)
 SELECT id,'one',workspace_incarnation,workspace_run_id,'app-'||md5(id),3000,'/',true,true,1,'active'
 FROM sandbox_instances WHERE id='one-main';
INSERT INTO sandbox_app_releases(id,app_label,spec,state)
 SELECT 'active',label,'{}','live' FROM sandbox_apps WHERE sandbox_id='one-main';
INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted)
 SELECT id,'active',workspace_incarnation,workspace_run_id,row_number() OVER(ORDER BY id)-1,true
 FROM sandbox_instances WHERE id IN ('one-main','one-peer');`)
	live := map[string]*sandbox.Instance{}
	for _, id := range []string{"one-main", "one-peer", "one-spare", "two-main"} {
		tenant, _, _ := strings.Cut(id, "-")
		live[id] = &sandbox.Instance{ID: id, Name: "alias-" + id, InstanceID: tenant, Status: sandbox.StatusRunning, LifecycleState: sandbox.LifecycleRunning, Config: sandbox.InstanceConfig{TenantID: tenant, SessionID: "session-" + id}}
	}
	h.manager.SeedLiveInstancesForTest(live)
}

var machineParam = regexp.MustCompile(`\{[^}]+\}`)

func (op machineRoute) request(ctx context.Context, handler http.Handler, id string) *httptest.ResponseRecorder {
	path := strings.NewReplacer("{sandbox_id}", id, "{session_id}", "session-"+id).Replace(op.path)
	req := httptest.NewRequestWithContext(ctx, op.method, machineParam.ReplaceAllString(path, "cmd"), nil)
	req.Header.Set("X-User-Role", "owner")
	req.Header.Set("X-Tenant-ID", "one")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func (op machineRoute) accepted() int {
	switch {
	case strings.HasSuffix(op.path, "/shell"):
		return http.StatusUpgradeRequired
	case strings.HasSuffix(op.path, "/browser/stream"):
		return http.StatusBadRequest
	case strings.HasSuffix(op.path, "/shell-sessions"):
		return http.StatusOK
	default:
		return http.StatusNoContent
	}
}

func TestMachineHTTPProduction(t *testing.T) {
	h := hostingFixture(t)
	// This matrix supplies verified platform decisions. Standalone streams
	// must additionally present their own live local session.
	policy, _, _ := hostingPolicy(t)
	h.server.SetEntryAuthorizationDB(policy)
	h.productionPool(t)
	router := mux.NewRouter()
	bind, routes := machineRoutes(t, router)
	// Use the real router, permissions and ownership checks. Stop at the
	// guest boundary. Shell and browser routes authenticate in the handler
	// and run with no WebSocket upgrade or guest backend.
	bind(h.server, func(_ http.HandlerFunc) http.Handler {
		return withRawDeviceTokenAuth(h.server.RequireSandboxOwnership(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			inst, ok := agentsv1.ResolvedSandboxFromContext(r.Context())
			require.True(t, ok)
			w.Header().Set("Checked-ID", inst.ID)
			w.WriteHeader(http.StatusNoContent)
		})), nil, nil, nil)
	})
	owner := hostingCallers[0].context(t.Context(), "one")
	for _, path := range []string{"/v1/sandbox/session-one-main/shell", "/v1/sandbox/instances/one-peer/browser/stream", "/v1/sandbox/one-main/command"} {
		method := "GET"
		if strings.HasSuffix(path, "/command") {
			method = "POST"
		}
		req := httptest.NewRequestWithContext(owner, method, path, nil)
		req.Header.Set("Cookie", "session=test")
		req.Header.Set("Origin", "https://untrusted.invalid")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, 403, w.Code, path)
	}
	member := hostingCallers[2].context(t.Context(), "one")
	unverified := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), "one"), "user"))
	for _, op := range routes {
		write := op.permission == "sandboxes.write" || op.permission == "sandboxes.delete"
		if !write {
			continue
		}
		t.Run(op.method+" "+op.path, func(t *testing.T) {
			for _, id := range []string{"one-main", "one-peer"} {
				for _, actor := range hostingCallers {
					want := http.StatusForbidden
					if actor.production && (op.permission != "sandboxes.delete" || actor.remove) {
						want = op.accepted()
					}
					w := op.request(actor.context(t.Context(), "one"), router, id)
					require.Equalf(t, want, w.Code, "%s %s: %s", actor.name, id, w.Body.String())
				}
				if strings.HasSuffix(op.path, "/recover") {
					_, err := h.store.DB.Exec(`UPDATE sandbox_instances SET desired_state='terminated' WHERE id=$1`, id)
					require.NoError(t, err)
					for _, actor := range hostingCallers {
						want := http.StatusForbidden
						if actor.production && actor.remove {
							want = op.accepted()
						}
						w := op.request(actor.context(t.Context(), "one"), router, id)
						require.Equal(t, want, w.Code, actor.name)
					}
					_, err = h.store.DB.Exec(`UPDATE sandbox_instances SET desired_state='running' WHERE id=$1`, id)
					require.NoError(t, err)
				}
				if strings.Contains(op.path, "{sandbox_id}") {
					w := op.request(member, router, "alias-"+id)
					require.Equal(t, 403, w.Code, w.Body.String())
					w = op.request(hostingCallers[0].context(t.Context(), "one"), router, "alias-"+id)
					require.Equal(t, op.accepted(), w.Code, w.Body.String())
					if checked := w.Header().Get("Checked-ID"); checked != "" {
						require.Equal(t, id, checked)
					}
				}
			}
			require.Equal(t, 403, op.request(unverified, router, "one-main").Code)
			other := hostingCallers[0].context(t.Context(), "two")
			foreign := op.request(other, router, "one-main")
			absent := op.request(other, router, "absent")
			require.Equal(t, 404, foreign.Code)
			require.Equal(t, absent.Code, foreign.Code)
			require.Equal(t, absent.Body.String(), foreign.Body.String())
			require.Equal(t, op.accepted(), op.request(member, router, "one-spare").Code, "placed dev machine")
		})
	}

	pgscratch.MustExec(t, h.store.DB, `DELETE FROM hosting_placements WHERE sandbox_id='one-main'`)
	for _, op := range routes {
		require.Equal(t, op.accepted(), op.request(member, router, "one-peer").Code, op.path)
	}
	pgscratch.MustExec(t, h.store.DB, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	for _, op := range routes {
		want := op.accepted()
		if op.permission == "sandboxes.write" || op.permission == "sandboxes.delete" {
			want = 503
		}
		require.Equal(t, want, op.request(member, router, "one-main").Code, op.path)
	}
	outside := &projects.Store{Instances: projects.Instances{"two": {}}}
	h.apps.Projects = outside
	h.manager.SetProductionPolicy(outside)
	for _, op := range routes {
		require.Equal(t, op.accepted(), op.request(member, router, "one-main").Code, "unlisted "+op.path)
	}
	h.apps.Projects = nil
	h.manager.SetProductionPolicy(nil)
	for _, op := range routes {
		require.Equal(t, op.accepted(), op.request(member, router, "one-main").Code, op.path)
	}
}
