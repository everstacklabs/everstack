package serve

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/stretchr/testify/require"
)

func TestProductionDatabaseRemovalReview(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		project bool
	}{
		{"saved", false}, {"active", true}, {"pending", false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			h := hostingFixture(t)
			ctx := hostingCallers[0].context(t.Context(), "one")
			p := h.create(t, "one")
			placed := h.place(t, "one", p)
			svc := h.databaseID(t)
			h.liveLink(t, "one-main", svc)
			db := h.store.DB
			switch tc.mode {
			case "saved":
				pgscratch.MustExec(t, db, `UPDATE sandbox_apps SET active_release=NULL,published=false`)
			case "active":
				pgscratch.MustExec(t, db, `UPDATE sandbox_app_environments SET is_current=false`)
			case "pending":
				pgscratch.MustExec(t, db, `UPDATE sandbox_app_environments SET is_current=false;
     UPDATE sandbox_apps SET pending_release=active_release,active_release=NULL,published=false;
     UPDATE sandbox_app_releases SET state='building'`)
			}
			data, err := h.store.Create(ctx, "one", "user", "db", "Database")
			require.NoError(t, err)
			_, err = h.store.Place(ctx, "one", data.ID, data.ProductionID, projects.Placement{Revision: 1, Slug: "db", Name: "Store", ServiceID: svc})
			require.NoError(t, err, "the app already has production protection")
			project := projectRoot + "/" + p.ID
			component := project + "/environments/" + p.ProductionID + "/placements/" + placed.ComponentID
			body := func(fp string) string {
				if fp == "" {
					return `{"revision":2}`
				}
				return fmt.Sprintf(`{"revision":2,"automation_fingerprint":%q}`, fp)
			}
			check := func(path, fp, name string) string {
				t.Helper()
				var c struct {
					Code        string              `json:"code"`
					Fingerprint string              `json:"fingerprint"`
					Automations []map[string]string `json:"automations"`
				}
				require.NoError(t, json.Unmarshal([]byte(h.call(t, ctx, "DELETE", path, body(fp), 409)), &c))
				require.Equal(t, "automation_confirmation_required", c.Code)
				require.Equal(t, []map[string]string{{"kind": "production_database", "id": svc, "name": name}}, c.Automations)
				require.Regexp(t, "^[0-9a-f]{64}$", c.Fingerprint)
				require.ErrorIs(t, h.store.CheckMachines(hostingCallers[2].context(t.Context(), "one"), "one", []string{"one-main"}, false), projects.ErrForbidden)
				return c.Fingerprint
			}
			path, other, want := component, project, 200
			if tc.project {
				path, other, want = project, component, 204
			}
			first := check(path, "", "store")
			require.Equal(t, first, check(path, "", "store"))
			require.NotEqual(t, first, check(other, first, "store"), "scope confirmations to the operation")
			pgscratch.MustExec(t, db, `UPDATE sandbox_app_services SET name='renamed' WHERE tenant_id='one'`)
			fresh := check(path, first, "renamed")
			require.NotEqual(t, first, fresh)
			h.call(t, ctx, "DELETE", path, body("short"), 400)
			h.call(t, hostingCallers[0].context(t.Context(), "two"), "DELETE", path, body(fresh), 404)
			h.call(t, hostingCallers[2].context(t.Context(), "one"), "DELETE", path, body(fresh), 403)
			res := h.call(t, ctx, "DELETE", path, body(fresh), want)
			if want == 200 {
				require.Contains(t, res, `"revision":3`)
			} else {
				require.Empty(t, res)
			}
			require.NoError(t, h.store.CheckMachines(t.Context(), "one", []string{"one-main"}, false))
			require.ErrorIs(t, h.store.CheckDatabase(t.Context(), "one", svc), projects.ErrForbidden)
			var count int
			require.NoError(t, db.Get(&count, `SELECT count(*) FROM sandbox_app_environment_services WHERE tenant_id='one' AND service_id=$1`, svc))
			require.Equal(t, 1, count)
		})
	}
}

func TestProductionDatabaseRemovalScope(t *testing.T) {
	h := hostingFixture(t)
	ctx := hostingCallers[0].context(t.Context(), "one")
	p := h.create(t, "one")
	placed := h.place(t, "one", p)
	svc := h.databaseID(t)
	h.liveLink(t, "one-main", svc)
	_, err := h.store.Place(ctx, "one", p.ID, p.ProductionID, projects.Placement{Revision: 2, Slug: "db", Name: "Store", ServiceID: svc})
	require.NoError(t, err)
	project := projectRoot + "/" + p.ID
	remove := project + "/environments/" + p.ProductionID + "/placements/" + placed.ComponentID
	require.Contains(t, h.call(t, ctx, "DELETE", remove, `{"revision":3}`, 409), "production_database")
	h.call(t, ctx, "DELETE", strings.Replace(remove, placed.ComponentID, "unknown", 1), `{"revision":3}`, 404)
	// Project deletion unplaces the linked database in the same transaction.
	h.call(t, ctx, "DELETE", project, `{"revision":3}`, 204)
	require.NoError(t, h.store.CheckDatabase(t.Context(), "one", svc))
}

func TestProductionDatabaseRemovalAnchors(t *testing.T) {
	h := hostingFixture(t)
	ctx := hostingCallers[0].context(t.Context(), "one")
	main := h.create(t, "one")
	h.place(t, "one", main)
	peer, err := h.store.Create(ctx, "one", "user", "replica", "Replica")
	require.NoError(t, err)
	_, err = h.store.Place(ctx, "one", peer.ID, peer.ProductionID, projects.Placement{Revision: 1, SandboxID: "one-peer", Name: "Peer", Slug: "peer"})
	require.NoError(t, err)
	svc := h.databaseID(t)
	_, release := h.liveLink(t, "one-main", svc)
	// A peer can be placed separately if the pool changed with the flag off.
	_, err = h.store.DB.Exec(`INSERT INTO sandbox_app_targets(sandbox_id,release_id,incarnation,run_id,position,wanted)
 SELECT id,$1,workspace_incarnation,workspace_run_id,1,false FROM sandbox_instances WHERE id='one-peer'`, release)
	require.NoError(t, err)
	data, err := h.store.Create(ctx, "one", "user", "database", "Database")
	require.NoError(t, err)
	_, err = h.store.Place(ctx, "one", data.ID, data.ProductionID, projects.Placement{Revision: 1, Name: "Store", Slug: "store", ServiceID: svc})
	require.NoError(t, err)
	remove := func(id string, want int) string {
		return h.call(t, ctx, "DELETE", projectRoot+"/"+id, `{"revision":2}`, want)
	}
	remove(main.ID, 204)
	require.ErrorIs(t, h.store.CheckMachines(t.Context(), "one", []string{"one-main"}, false), projects.ErrForbidden)
	require.Contains(t, remove(peer.ID, 409), "production_database")
	pgscratch.MustExec(t, h.store.DB, `UPDATE sandbox_instances SET workspace_incarnation='replacement' WHERE id='one-peer'`)
	remove(peer.ID, 204)
}
