package serve

import (
	"fmt"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/volstore"
	"github.com/stretchr/testify/require"
)

func TestProductionPoolPlacement(t *testing.T) {
	h := hostingFixture(t)
	h.productionPool(t)
	db := h.store.DB
	pgscratch.MustExec(t, db, `DELETE FROM hosting_placements WHERE sandbox_id='one-main';
 DELETE FROM sandbox_crons; DELETE FROM sandbox_webhooks;
 UPDATE sandbox_app_targets SET wanted=false WHERE sandbox_id='one-peer';
 INSERT INTO sandbox_volumes(id,tenant_id,name) VALUES ('disk','one','Disk')`)
	ctx := hostingCallers[0].context(t.Context(), "one")
	p, err := h.store.Create(ctx, "one", "user", "target", "Target")
	require.NoError(t, err)
	path := projectRoot + "/" + p.ID + "/environments/" + p.ProductionID + "/placements"
	place := func(want int) string {
		t.Helper()
		return h.call(t, ctx, "POST", path, `{"revision":1,"sandbox_id":"one-main","slug":"web","name":"Web"}`, want)
	}
	const volume = "Production apps can't use volumes yet. Unmount the volume first."
	const control = "Production apps can't use browser or desktop control ports."
	pgscratch.MustExec(t, db, `INSERT INTO sandbox_volume_mounts(tenant_id,volume_id,sandbox_id,mount_path,read_only) VALUES ('one','disk','one-peer','/data',true)`)
	require.Contains(t, place(409), volume)
	pgscratch.MustExec(t, db, `DELETE FROM sandbox_volume_mounts; UPDATE sandbox_instances SET config='{"storage_mounts":[{"type":"everstack-volume","bucket":"disk"}]}' WHERE id='one-main'`)
	require.Contains(t, place(409), volume)
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET config='{}' WHERE id='one-main'`)
	_, err = db.Exec(`UPDATE sandbox_instances SET config=jsonb_build_object('env_vars',jsonb_build_object(
 'SANDBOX_MOUNTS_JSON',jsonb_build_array(jsonb_build_object('Type','r2','Bucket',$1::text,'SubPath','volumes/disk','secret_access_key','DO_NOT_RETURN'))::text))
 WHERE id='one-peer'`, volstore.BucketName("one"))
	require.NoError(t, err)
	require.Contains(t, place(409), volume)
	pgscratch.MustExec(t, db, `UPDATE sandbox_instances SET config='{"browser_sidecar":{"stream_port":7090,"cdp_port":9333}}' WHERE id='one-peer'`)
	for _, port := range []int{6080, 9222, 7090, 9333} {
		_, err = db.Exec(`UPDATE sandbox_apps SET port=$1 WHERE sandbox_id='one-main'`, port)
		require.NoError(t, err)
		require.Contains(t, place(409), control)
	}
	// A mount belonging to the former incarnation of a peer is irrelevant.
	pgscratch.MustExec(t, db, `UPDATE sandbox_apps SET port=3000 WHERE sandbox_id='one-main';
 UPDATE sandbox_instances SET workspace_incarnation='replaced',config='{"storage_mounts":[{"type":"everstack-volume","bucket":"disk"}]}' WHERE id='one-peer';
 UPDATE sandbox_instances SET config='{"storage_mounts":[{"type":"s3","bucket":"external"}],"env_vars":{"SANDBOX_MOUNTS_JSON":"invalid"}}' WHERE id='one-main'`)
	require.Contains(t, place(200), `"revision":2`)
}

func TestProductionDeploymentControlPorts(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	owner := hostingCallers[0].context(t.Context(), "one")
	pg := h.store.DB
	pgscratch.MustExec(t, pg, `UPDATE sandbox_instances SET config=config||'{"browser_sidecar":{"stream_port":7090,"cdp_port":9333}}' WHERE id='one-peer'`)
	for _, port := range []int{6080, 9222} {
		h.call(t, owner, "POST", hostingApp, fmt.Sprintf(`{"public":true,"port":%d}`, port), 409)
	}
	peer, ok := h.manager.GetBySandboxID("one-peer")
	require.True(t, ok)
	peer.Config.BrowserSidecar = &sandbox.BrowserSidecarConfig{CDPPort: 9444, StreamPort: 7100}
	for _, port := range []int{7090, 9333, 9444, 7100} {
		h.call(t, owner, "POST", hostingApp, fmt.Sprintf(`{"public":true,"port":%d,"keep_running":true,"source":{"repo":"sample/app","start":"run","pool":["one-peer"]}}`, port), 409)
	}
	var count int
	require.NoError(t, pg.Get(&count, `SELECT count(*) FROM sandbox_apps`))
	require.Zero(t, count)
	h.apps.Projects = nil
	h.call(t, owner, "POST", hostingApp, `{"public":true,"port":6080}`, 200)
}

func TestProductionDeploymentMountedPeer(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	owner := hostingCallers[0].context(t.Context(), "one")
	pgscratch.MustExec(t, h.store.DB, `UPDATE sandbox_instances SET config=config||'{"storage_mounts":[{"type":"everstack-volume","bucket":"disk"}]}' WHERE id='one-peer'`)
	body := `{"public":true,"port":3000,"keep_running":true,"source":{"repo":"sample/app","start":"run","pool":["one-peer"]}}`
	require.Contains(t, h.call(t, owner, "POST", hostingApp, body, 409), "Production apps can't use volumes yet.")
	h.apps.Projects = nil
	h.call(t, owner, "POST", hostingApp, body, 200)
}

func TestProductionControlPortReplay(t *testing.T) {
	h := hostingFixture(t)
	h.place(t, "one", h.create(t, "one"))
	owner := hostingCallers[0].context(t.Context(), "one")
	version, release := h.liveLink(t, "one-main", h.databaseID(t))
	_, err := h.store.DB.Exec(`UPDATE sandbox_app_releases SET spec=jsonb_set(spec,'{Port}','6080') WHERE id=$1`, release)
	require.NoError(t, err)
	h.call(t, owner, "POST", hostingApp, fmt.Sprintf(`{"public":true,"rollback":%q}`, release), 409)
	h.call(t, owner, "POST", hostingApp, fmt.Sprintf(`{"public":true,"port":9222,"redeploy":%q,"variables":{"version":%q,"set":[{"name":"OTHER","value":"new","secret":false}]}}`, release, version), 409)
	var active string
	require.NoError(t, h.store.DB.Get(&active, `SELECT active_release FROM sandbox_apps WHERE sandbox_id='one-main' AND pending_release IS NULL`))
	require.Equal(t, release, active)
	h.call(t, owner, "POST", "/v1/sandbox/instances/one-spare/app", `{"public":true,"port":6080}`, 200)
}
