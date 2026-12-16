package serve

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/gateway"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/snapshots"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/require"
)

func TestProductionSnapshotSource(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	pgscratch.MustExec(t, h.store.DB, `UPDATE sandbox_instances SET tenant_id=instance_id`)
	h.server.SetSnapshotRepository(snapshots.NewRepository(h.store.DB))
	router := mux.NewRouter()
	tenant := func(f http.HandlerFunc) http.Handler { return h.server.RequireVerifiedTenant(f) }
	list, create, get, remove := tenant(h.server.HandleListSnapshots), tenant(h.server.HandleCreateSnapshot), tenant(h.server.HandleGetSnapshot), tenant(h.server.HandleDeleteSnapshot)
	registerSnapshotRoutes(func(pattern, method, permission string, handler *http.Handler) {
		router.Handle(pattern, withRawPermission(nil, pattern, permission, *handler)).Methods(method)
	}, &list, &create, &get, &remove)
	h.Handler = router
	for _, id := range []string{"one-main", "one-peer", "alias-one-main", "alias-one-peer"} {
		for _, actor := range hostingCallers {
			h.call(t, actor.context(t.Context(), "one"), "POST", "/v1/snapshots", `{"name":"`+uuid.NewString()+`","from_sandbox_id":"`+id+`"}`, wantAccess(actor.production, 201))
		}
	}
	member := hostingCallers[2].context(t.Context(), "one")
	h.call(t, member, "POST", "/v1/snapshots", `{"name":"free","from_sandbox_id":"one-spare"}`, 201)
	foreign := h.call(t, member, "POST", "/v1/snapshots", `{"name":"free","from_sandbox_id":"two-main"}`, 404)
	require.Equal(t, foreign, h.call(t, member, "POST", "/v1/snapshots", `{"name":"free","from_sandbox_id":"unknown"}`, 404))
	pgscratch.MustExec(t, h.store.DB, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	h.call(t, member, "POST", "/v1/snapshots", `{"name":"test","from_sandbox_id":"one-main"}`, 503)
	h.apps.Projects = nil
	h.call(t, member, "POST", "/v1/snapshots", `{"name":"test","from_sandbox_id":"one-main"}`, 201)
}

func TestProductionAutomation(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	// Leave the guests offline. Jobs admitted by policy record an attempt.
	mgr := &sandbox.SandboxManager{}
	mgr.SetDBForTest(h.store.DB)
	mgr.SetProductionPolicy(h.store)
	h.server.SetSandboxManager(mgr)
	gw := runtime.NewServeMux()
	require.NoError(t, h.server.RegisterGateway(t.Context(), gw, "", nil))
	h.Handler = gw
	pgscratch.MustExec(t, h.store.DB, `
INSERT INTO sandbox_crons(id,tenant_id,sandbox_id,session_id,name,schedule,command)
 SELECT row_number() OVER(ORDER BY id),instance_id,id,session_id,id,'* * * * *','true'
 FROM sandbox_instances WHERE instance_id='one';
INSERT INTO sandbox_webhooks(tenant_id,sandbox_id,session_id,name,path,secret,command)
 SELECT instance_id,id,session_id,id,id,'test','true' FROM sandbox_instances WHERE instance_id='one';`)
	for i := 1; i <= 2; i++ {
		path := "/v1/agents/crons/" + strconv.Itoa(i) + "/run"
		for _, actor := range hostingCallers {
			h.call(t, actor.context(t.Context(), "one"), "POST", path, "", wantAccess(actor.production, 200))
		}
		h.call(t, hostingCallers[0].context(t.Context(), "two"), "POST", path, "", 404)
	}
	member := hostingCallers[2].context(t.Context(), "one")
	h.call(t, member, "POST", "/v1/agents/crons/3/run", "", 200)
	pgscratch.MustExec(t, h.store.DB, `UPDATE sandbox_crons SET last_run_at=NULL,next_run_at=NOW()-interval '1 minute'`)
	func() {
		scheduler := sandbox.NewCronScheduler(mgr, 25*time.Millisecond)
		defer scheduler.Stop()
		require.Eventually(t, func() bool {
			var n int
			return h.store.DB.Get(&n, `SELECT count(*) FROM sandbox_crons WHERE next_run_at>now()`) == nil && n == 3
		}, 4*time.Second, 20*time.Millisecond)
	}()
	var ran []string
	require.NoError(t, h.store.DB.Select(&ran, `SELECT sandbox_id FROM sandbox_crons WHERE last_run_at IS NOT NULL`))
	require.Equal(t, []string{"one-spare"}, ran)
	hook := gateway.NewWebhookHandler(sandbox.NewWebhookRouter(mgr))
	invoke := func(ctx context.Context, id string, want int) {
		t.Helper()
		mac := hmac.New(sha256.New, []byte("test"))
		mac.Write([]byte("event"))
		r := httptest.NewRequestWithContext(ctx, "POST", "/wh/"+id, strings.NewReader("event"))
		r.Header.Set("X-Webhook-Signature", hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		hook.ServeHTTP(w, r, id)
		require.Equal(t, want, w.Code, w.Body.String())
	}
	for _, id := range []string{"one-main", "one-peer"} {
		invoke(t.Context(), id, 403)
		invoke(hostingCallers[0].context(t.Context(), "one"), id, 403)
	}
	invoke(t.Context(), "one-spare", 503)
	pgscratch.MustExec(t, h.store.DB, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	invoke(t.Context(), "one-main", 503)
	h.call(t, member, "POST", "/v1/agents/crons/1/run", "", 503)
	mgr.SetProductionPolicy(nil)
	h.call(t, member, "POST", "/v1/agents/crons/1/run", "", 200)
}
