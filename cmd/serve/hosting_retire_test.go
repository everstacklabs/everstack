package serve

import (
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/access"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestProductionDatabaseRetire(t *testing.T) {
	h := hostingFixture(t)
	p := h.create(t, "one")
	svc := h.databaseID(t)
	owner := hostingCallers[0].context(t.Context(), "one")
	d, ok := entryaccess.RequestDecision(owner)
	require.True(t, ok)
	d.Perms = access.Set{"sandboxes.read": {}, "sandboxes.delete": {}}
	limited := entryaccess.WithDecision(owner, d)
	const body = `{"confirm_name":"store"}`
	const root = "/v1/sandbox/app-services/"
	path := root + svc
	reset := func() {
		pgscratch.MustExec(t, h.store.DB, `UPDATE sandbox_app_services SET status='ready',purge_after=NULL WHERE tenant_id='one'`)
	}
	h.call(t, limited, "DELETE", path, body, 204)
	reset()
	_, err := h.store.Place(owner, "one", p.ID, p.ProductionID, projects.Placement{Revision: 1, ServiceID: svc, Name: "Store", Slug: "store"})
	require.NoError(t, err)
	t.Run("write-required", func(t *testing.T) { h.call(t, limited, "DELETE", path, body, 403) })
	t.Run("agent", func(t *testing.T) { h.call(t, sandbox.WithAgentSandbox(owner), "DELETE", path, body, 403) })
	t.Run("cookie", func(t *testing.T) {
		h.call(t, owner, "DELETE", path, body, 403, "Cookie", "session=test", "Origin", "https://other.test")
	})
	var untouched bool
	require.NoError(t, h.store.DB.Get(&untouched, `SELECT purge_after IS NULL AND status='ready' FROM sandbox_app_services WHERE id=$1`, svc))
	require.True(t, untouched)
	var other string
	require.NoError(t, h.store.DB.Get(&other, `SELECT id FROM sandbox_app_services WHERE tenant_id='two'`))
	require.Equal(t, h.call(t, owner, "DELETE", root+other, body, 404), h.call(t, owner, "DELETE", root+"ffffffff-ffff-ffff-ffff-ffffffffffff", body, 404))
	for _, actor := range hostingCallers {
		t.Run(actor.name, func(t *testing.T) {
			h.call(t, actor.context(t.Context(), "one"), "DELETE", path, body, wantAccess(actor.production && actor.remove, 204))
			reset()
		})
	}
	h.apps.Projects = nil
	h.call(t, limited, "DELETE", path, body, 204)
}

// Pause after a placement has written both rows but before other gateways
// can see them. An owner with delete alone must recheck after that commit.
func TestRetireDuringDatabasePlacement(t *testing.T) {
	h := hostingFixture(t)
	ctx := hostingCallers[0].context(t.Context(), "one")
	d, ok := entryaccess.RequestDecision(ctx)
	require.True(t, ok)
	d.Perms = access.Set{"sandboxes.delete": {}, "sandboxes.read": {}}
	ctx = entryaccess.WithDecision(ctx, d)
	p := h.create(t, "one")
	svc := h.databaseID(t)
	tx, err := h.store.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('hosting-projects/one',0))`)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO hosting_components(tenant_id,project_id,id,kind,slug,name) VALUES ('one',$1,'db','postgres','db','Store')`, p.ID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO hosting_placements(tenant_id,project_id,environment_id,component_id,kind,service_id)
 VALUES ('one',$1,$2,'db','postgres',$3)`, p.ID, p.ProductionID, svc)
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(ctx, "DELETE", "/v1/sandbox/app-services/"+svc, strings.NewReader(`{"confirm_name":"store"}`))
	req.Header.Set("Content-Type", "application/json")
	code := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		code <- w.Code
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		return h.store.DB.Get(&waiting, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database())
   AND locktype='advisory' AND NOT granted AND mode='ShareLock')`) == nil && waiting
	}, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, tx.Commit())
	select {
	case got := <-code:
		require.Equal(t, 403, got)
	case <-time.After(5 * time.Second):
		t.Fatal("retirement stayed blocked after placement committed")
	}
}
