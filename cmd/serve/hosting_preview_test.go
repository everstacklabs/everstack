package serve

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/internal/gateway"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/stretchr/testify/require"
)

type previewGuest struct {
	jobGuest
	exposed []string
}

func (g *previewGuest) ExposePort(_ context.Context, id string, _ int, _ string) (int, error) {
	g.exposed = append(g.exposed, id)
	return 0, errors.New("recorded")
}
func (*previewGuest) UnexposePort(context.Context, string, int) error { return nil }

func TestProductionPreviewAutoExpose(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	guest := &previewGuest{}
	mgr := sandbox.NewManager(guest, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	mgr.SetDBForTest(h.store.DB)
	mgr.SetProductionPolicy(h.store)
	live := map[string]*sandbox.Instance{}
	for _, id := range []string{"one-main", "one-peer", "one-spare"} {
		inst, ok := h.manager.GetBySandboxID(id)
		require.True(t, ok)
		live[id] = inst
	}
	mgr.SeedLiveInstancesForTest(live)
	transport, err := gateway.NewTransportPool(gateway.MTLSConfig{})
	require.NoError(t, err)
	t.Cleanup(transport.Close)
	proxy := gateway.NewProxyHandler(gateway.NewSimpleLookup(mgr.LookupPortMapping, mgr.LookupPortMappingByPort), transport)
	request := func(ctx context.Context, id string, want int) {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
		r.Header.Set("Referer", "https://preview.test/_sandbox/"+id+"/port/3000/")
		r.AddCookie(&http.Cookie{Name: "_sbx_route", Value: id + ":3000"})
		w := httptest.NewRecorder()
		proxy.ServeByID(w, r, id, "3000", "/")
		require.Equal(t, want, w.Code)
		for _, fallback := range []func(http.ResponseWriter, *http.Request) bool{proxy.ServeRefererFallback, proxy.ServeCookieFallback} {
			w = httptest.NewRecorder()
			handled := fallback(w, r)
			require.Equal(t, want == 503, handled)
			if handled {
				require.Equal(t, want, w.Code)
			}
		}
	}
	for _, id := range []string{"one-main", "one-peer"} {
		request(t.Context(), id, 404)
		require.Empty(t, guest.exposed)
		for _, actor := range hostingCallers {
			request(actor.context(t.Context(), "one"), id, 404)
			if actor.production {
				require.Equal(t, []string{id, id, id}, guest.exposed)
			} else {
				require.Empty(t, guest.exposed)
			}
			guest.exposed = nil
		}
	}
	request(t.Context(), "one-spare", 404)
	require.Len(t, guest.exposed, 3)
	guest.exposed = nil
	pgscratch.MustExec(t, h.store.DB, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	request(t.Context(), "one-peer", 503)
	require.Empty(t, guest.exposed)
	mgr.SetProductionPolicy(nil)
	request(t.Context(), "one-peer", 404)
	require.Len(t, guest.exposed, 3)
}

func TestHostingPreviewEffectiveOwner(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	delete(h.store.Instances, "two")
	pgscratch.MustExec(t, h.store.DB, `UPDATE sandbox_instances SET config='{"browser_sidecar":{"stream_port":7090}}';
 INSERT INTO sandbox_ports(sandbox_id,session_id,tenant_id,port,subdomain,host_port,backend_target)
 SELECT id,session_id,tenant_id,7090,id,1,'test' FROM sandbox_instances WHERE id IN ('one-main','two-main')`)
	transport, err := gateway.NewTransportPool(gateway.MTLSConfig{})
	require.NoError(t, err)
	t.Cleanup(transport.Close)
	proxy := gateway.NewProxyHandler(gateway.NewSimpleLookup(h.manager.LookupPortMapping, h.manager.LookupPortMappingByPort), transport)
	proxy.SetUpgradeGuard(func(w http.ResponseWriter, r *http.Request, m *sandbox.PortMapping, _ http.Handler) {
		raw, err := json.Marshal(m)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "effective_instance")
		require.NotContains(t, string(raw), "EffectiveInstance")
		h.server.GuardPreviewStream(w, r, m, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	})
	live := make(map[string]*sandbox.Instance)
	for _, id := range []string{"one-main", "two-main"} {
		inst, ok := h.manager.GetBySandboxID(id)
		require.True(t, ok)
		live[id] = inst
	}
	check := func(t *testing.T, id string, status int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Upgrade", "websocket")
		r.Header.Set("X-Tenant-ID", "two")
		w := httptest.NewRecorder()
		proxy.ServeSubdomain(w, r, id)
		require.Equal(t, status, w.Code)
		w = httptest.NewRecorder()
		proxy.ServeByID(w, r, id, "7090", "/")
		require.Equal(t, status, w.Code)
		r.Header.Set("Referer", "https://preview.test/_sandbox/"+id+"/port/7090/")
		r.AddCookie(&http.Cookie{Name: "_sbx_route", Value: id + ":7090"})
		for _, fallback := range []func(http.ResponseWriter, *http.Request) bool{proxy.ServeCookieFallback, proxy.ServeRefererFallback} {
			w = httptest.NewRecorder()
			require.True(t, fallback(w, r))
			require.Equal(t, status, w.Code)
		}
	}
	check(t, "one-main", 403)
	check(t, "two-main", 204)
	db := h.store.DB
	// Port upserts can retain an old backend tenant. Only the exact
	// sandbox ID identifies the instance, even across gateway replicas.
	pgscratch.MustExec(t, db, `UPDATE sandbox_ports SET tenant_id = CASE sandbox_id WHEN 'one-main' THEN 'two' ELSE 'one' END`)
	t.Run("stale tenant", func(t *testing.T) {
		h.manager.SeedInstancesForTest(nil)
		t.Cleanup(func() { h.manager.SeedInstancesForTest(live) })
		check(t, "one-main", 403)
		check(t, "two-main", 204)
	})
	// Port discovery still works. No permission store is available.
	h.store.DB = nil
	check(t, "one-main", 503)
	t.Run("unlisted needs only the port query", func(t *testing.T) {
		pgscratch.MustExec(t, db, `ALTER TABLE sandbox_instances RENAME TO unavailable_instances;
            UPDATE sandbox_ports SET subdomain='TwO-Main' WHERE sandbox_id='two-main'`)
		check(t, "two-main", 204)
	})
}
