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

type jobGuest struct {
	sandbox.Backend
	ran chan string
}

func (*jobGuest) Name() string { return "test" }
func (b *jobGuest) Exec(_ context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	b.ran <- id
	return &sandbox.ExecResult{}, nil
}

func TestProductionAutomation(t *testing.T) {
	h := hostingFixture(t)
	db := h.store.DB
	// A preexisting job on the origin is accepted when the owner places it.
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET tenant_id=instance_id,session_id='session-'||id;
 INSERT INTO sandbox_crons(tenant_id,sandbox_id,session_id,name,schedule,command)
 VALUES('one','one-main','session-one-main','before','* * * * *','true');
 INSERT INTO sandbox_webhooks(tenant_id,sandbox_id,session_id,name,path,secret,command)
 VALUES('one','one-main','session-one-main','before','one-main','test','true')`)
	h.productionPool(t)
	guest := &jobGuest{ran: make(chan string, 40)}
	mgr := sandbox.NewManager(guest, sandbox.GlobalSandboxConfig{})
	t.Cleanup(func() { mgr.SeedSessionsForTest(nil); _ = mgr.DestroyAll(context.Background()) })
	mgr.SetDBForTest(db)
	mgr.SetProductionPolicy(h.store)
	live := map[string]*sandbox.Instance{}
	for _, id := range []string{"one-main", "one-peer", "one-spare"} {
		inst, ok := h.manager.GetBySandboxID(id)
		require.True(t, ok)
		live[id] = inst
	}
	mgr.SeedLiveInstancesForTest(live)
	h.server.SetSandboxManager(mgr)
	gw := runtime.NewServeMux()
	require.NoError(t, h.server.RegisterGateway(t.Context(), gw, "", nil))
	h.Handler = gw
	owner := hostingCallers[0].context(t.Context(), "one")
	member := hostingCallers[2].context(t.Context(), "one")
	create := func(ctx context.Context, id string, want int) {
		t.Helper()
		data := `{"name":"after-` + id + `","command":"true","session_id":"session-` + id + `","sandbox_id":"` + id + `"`
		h.call(t, ctx, "POST", "/v1/sandbox/crons", data+`,"schedule":"* * * * *"}`, want)
		h.call(t, ctx, "POST", "/v1/sandbox/webhooks", data+"}", want)
	}
	create(member, "one-peer", 403)
	create(owner, "one-peer", 200)
	create(member, "one-spare", 200)
	h.call(t, member, "PATCH", "/v1/sandbox/crons/1", `{"command":"false"}`, 403)
	pgscratch.MustExec(t, db, `UPDATE sandbox_webhooks SET path=sandbox_id,secret='test'`)
	for i := 1; i <= 2; i++ {
		path := "/v1/agents/crons/" + strconv.Itoa(i) + "/run"
		for _, actor := range hostingCallers {
			h.call(t, actor.context(t.Context(), "one"), "POST", path, "", wantAccess(actor.production, 200))
		}
		h.call(t, hostingCallers[0].context(t.Context(), "two"), "POST", path, "", 404)
	}
	h.call(t, member, "POST", "/v1/agents/crons/3/run", "", 200)
	for len(guest.ran) > 0 {
		<-guest.ran
	}
	run := func() {
		t.Helper()
		pgscratch.MustExec(t, db, `UPDATE sandbox_crons SET last_run_at=NULL,next_run_at=NOW()-interval '1 minute'`)
		scheduler := sandbox.NewCronScheduler(mgr, 25*time.Millisecond)
		defer scheduler.Stop()
		require.Eventually(t, func() bool {
			var n int
			return db.Get(&n, `SELECT count(*) FROM sandbox_crons WHERE next_run_at>now()`) == nil && n == 3
		}, 5*time.Second, 20*time.Millisecond)
	}
	run()
	var ran []string
	for len(guest.ran) > 0 {
		ran = append(ran, <-guest.ran)
	}
	require.ElementsMatch(t, []string{"one-main", "one-peer", "one-spare"}, ran)
	hook := gateway.NewWebhookHandler(sandbox.NewWebhookRouter(mgr))
	invoke := func(ctx context.Context, id string, want int) {
		t.Helper()
		mac := hmac.New(sha256.New, []byte("test"))
		event := "event"
		if want == 403 {
			event = "DO_NOT_RETURN"
		}
		mac.Write([]byte(event))
		r := httptest.NewRequestWithContext(ctx, "POST", "/wh/"+id, strings.NewReader(event))
		r.Header.Set("X-Webhook-Signature", hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		hook.ServeHTTP(w, r, id)
		require.Equal(t, want, w.Code, w.Body.String())
		if want == 403 {
			require.Contains(t, w.Body.String(), "different machine running a production app")
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		}
	}
	for _, id := range []string{"one-main", "one-peer", "one-spare"} {
		invoke(t.Context(), id, 200)
		require.Len(t, guest.ran, 1)
		require.Equal(t, id, <-guest.ran)
	}
	mgr.SeedSessionsForTest(map[string]*sandbox.Instance{"session-one-main": live["one-peer"], "session-one-peer": live["one-peer"], "session-one-spare": live["one-main"]})
	run()
	var reason string
	require.NoError(t, db.Get(&reason, `SELECT last_error FROM sandbox_crons WHERE id=1 AND last_run_at IS NULL`))
	require.Contains(t, reason, "different machine running a production app")
	require.Len(t, guest.ran, 1)
	require.Equal(t, "one-peer", <-guest.ran)
	invoke(t.Context(), "one-main", 403)
	invoke(owner, "one-main", 403)
	invoke(t.Context(), "one-spare", 403)
	require.Empty(t, guest.ran)
	for _, kind := range []string{"cron", "webhook"} {
		path := "/v1/sandbox/triggers?trigger_type=" + kind
		history := h.call(t, owner, "GET", path, "", 200)
		require.Contains(t, history, `"skipped"`)
		require.Contains(t, history, "different machine running a production app")
		require.NotContains(t, h.call(t, hostingCallers[0].context(t.Context(), "two"), "GET", path, "", 200), "different machine")
	}
	var disclosed int
	require.NoError(t, db.Get(&disclosed, `SELECT count(*) FROM sandbox_triggers WHERE status='skipped' AND
 (webhook_body IS NOT NULL OR COALESCE(webhook_headers, '{}'::jsonb)<>'{}'::jsonb)`))
	require.Zero(t, disclosed)
	pgscratch.MustExec(t, h.store.DB, `ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	invoke(t.Context(), "one-main", 503)
	h.call(t, member, "POST", "/v1/agents/crons/1/run", "", 503)
	mgr.SetProductionPolicy(nil)
	h.call(t, member, "POST", "/v1/agents/crons/1/run", "", 200)
}
func (*jobGuest) List(context.Context) ([]*sandbox.Instance, error) { return nil, nil }
